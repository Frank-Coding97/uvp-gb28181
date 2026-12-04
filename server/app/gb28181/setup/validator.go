package setup

import (
	"fmt"
	"net"
	"sort"
	"strings"
)

type ValidationError struct {
	Fields map[string]string `json:"fields"`
	cause  error
}

// Error 同时给出字段名与原因。
//
// ⛔ 别退回「只报字段数量」：这条字符串是**日志里唯一能看到的内容**
// （controllers.Common.Fail → logging.Error，只取 err.Error()，
// Fields map 只进了 HTTP 响应体）。只打数量时，现场从日志永远分不清是哪个
// 字段不合格，只能让用户开 F12 抓响应体才能继续查。
// 排序是必须的：map 遍历顺序随机，不排的话同样一组错误在日志里每次都不一样。
func (e *ValidationError) Error() string {
	if len(e.Fields) == 0 {
		return "invalid SIP configuration"
	}
	keys := make([]string, 0, len(e.Fields))
	for field := range e.Fields {
		keys = append(keys, field)
	}
	sort.Strings(keys)
	details := make([]string, 0, len(keys))
	for _, field := range keys {
		details = append(details, field+"="+e.Fields[field])
	}
	return fmt.Sprintf("invalid SIP configuration: %d field(s): %s", len(e.Fields), strings.Join(details, "; "))
}

func (e *ValidationError) Unwrap() error { return e.cause }

// ValidateSIPConfigRequest 校验一次 SIP 配置保存请求。
//
// requirement 由调用方给出（见 MediaAddressPolicy.Requirements）：三个媒体地址
// 是否必填取决于**当前选中的监听网卡**——真实网卡可留空（运行时自动跟随该网卡），
// 虚拟网卡 / 0.0.0.0 必须手填。⛔ 别把它简化成常量：那会让前端允许留空、后端照样拒。
func ValidateSIPConfigRequest(req SaveSIPConfigRequest, hasExistingPassword bool, requirement MediaAddressRequirement) error {
	fields := make(map[string]string)
	if !req.DeploymentMode.Valid() {
		fields["deploymentMode"] = "必须是局域网（lan）或公网（public）"
	}
	if !validIPv4(req.ListenIP, true) {
		fields["listenIp"] = "必须是合法的 IPv4 地址"
	}
	allowDynamicAdvertise := req.DeploymentMode == DeploymentLAN && req.ListenIP == wildcardIPv4 && req.AdvertiseIP == ""
	if !allowDynamicAdvertise && !validIPv4(req.AdvertiseIP, false) {
		fields["advertiseIp"] = "必须填写具体 IPv4 地址（不能是 0.0.0.0 或 127.x 回环地址）"
	}
	// Hook IP：留空是否可接受见 requirement；填了就必须是具体 IP（不是域名、不是通配）。
	if strings.TrimSpace(req.HookIP) == "" {
		if requirement.HookIP {
			fields["hookIp"] = "必填：当前监听网卡无法自动推断出可用地址，请手填 ZLMediaKit 能回调到的地址"
		}
	} else if !validMediaIP(req.HookIP) {
		fields["hookIp"] = "必须是具体的 IPv4 地址（不能是域名或 0.0.0.0）"
	}
	// SDP IP是设备往回推RTP 的目标地址。留空**只在能推断出兜底地址时**才允许
	// （局域网跟随选中网卡、公网跟随公网接入 IP），且填了值就必须是设备可达的具体地址。
	//
	// ⛔⛔ 为什么非空值必须拒绝回环/未指定地址,而不是像 stream_ip 那样"留空沿用现有策略":
	// 该字段失效的表征是**信令全成功但没有画面** —— INVITE 被接受、SDP 正常协商、
	// 10 秒后 play_timeout、ZLM 侧零 RTP 包。现场根本看不出是配置问题。
	// 所以宁可保存时报错,也不让用户走到那一步。参考 wvp-GB28181-pro:
	// 它的 sdp-ip 兜底是 `media.ip`(裸机 127.0.0.1 / Docker 容器名),
	// 两种部署下都不可用 —— 差别只是"填了才对",填错的表现和我们一样静默。
	if strings.TrimSpace(req.SDPIP) == "" {
		if requirement.SDPIP {
			fields["sdpIp"] = sdpIPRejectionReason("")
		}
	} else if reason := sdpIPRejectionReason(req.SDPIP); reason != "" {
		fields["sdpIp"] = reason
	}
	// Stream IP：留空是否可接受见 requirement；填了就必须是 IP 或域名。
	if strings.TrimSpace(req.StreamIP) == "" {
		if requirement.StreamIP {
			fields["streamIp"] = "必填：当前监听网卡无法自动推断出可用地址，请手填播放地址"
		}
	} else if !validMediaHost(req.StreamIP) {
		fields["streamIp"] = "必须是不带协议、端口和路径的 IP 或域名"
	}
	if req.Port < 1 || req.Port > 65535 {
		fields["port"] = "必须在 1 到 65535 之间"
	}
	if len(req.ServerID) != 20 || !asciiDigits(req.ServerID) {
		fields["serverId"] = "必须是 20 位数字"
	}
	if len(req.Domain) != 10 || !asciiDigits(req.Domain) {
		fields["domain"] = "必须是 10 位数字"
	}
	var cause error
	if req.Password == nil {
		// nil = 前端不改密码.只有首次配置 (hasExistingPassword=false) 时才要求必填.
		if !hasExistingPassword {
			fields["password"] = "必填"
			cause = ErrSIPPasswordRequired
		}
	} else if reason := checkPasswordStrength(*req.Password); reason != "" {
		fields["password"] = reason
	}
	if len(fields) > 0 {
		return &ValidationError{Fields: fields, cause: cause}
	}
	return nil
}

func validIPv4(value string, allowWildcard bool) bool {
	ip := net.ParseIP(value)
	if ip == nil || ip.To4() == nil || value != ip.To4().String() {
		return false
	}
	if ip.IsUnspecified() {
		return allowWildcard
	}
	return !ip.IsLoopback()
}

func asciiDigits(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}

// checkPasswordStrength 返回空字符串表示密码合规,否则返回给前端展示的原因.
// 规则:
//   - 长度 >= 8
//   - 至少 3 类字符(大写/小写/数字/特殊)
//   - 不在常见弱口令黑名单
//
// 原因:GB28181 SIP 注册暴力破解频发,弱口令是主要入口.
var commonWeakPasswords = map[string]struct{}{
	"12345678":      {},
	"123456789":     {},
	"1234567890":    {},
	"12345678901":   {},
	"123456789012":  {},
	"password":      {},
	"passw0rd":      {},
	"password123":   {},
	"qwerty":        {},
	"qwerty123":     {},
	"admin":         {},
	"admin123":      {},
	"admin1234":     {},
	"administrator": {},
	"root":          {},
	"root123":       {},
	"sipserver":     {},
	"gb28181":       {},
	"12345678a":     {},
	"abc12345":      {},
	"111111111111":  {},
	"000000000000":  {},
	"aaaaaaaaaaaa":  {},
	"iloveyou":      {},
}

func checkPasswordStrength(password string) string {
	if len(password) < 8 {
		return "长度至少 8 位"
	}
	var hasUpper, hasLower, hasDigit, hasSpecial bool
	for i := 0; i < len(password); i++ {
		c := password[i]
		switch {
		case c >= 'A' && c <= 'Z':
			hasUpper = true
		case c >= 'a' && c <= 'z':
			hasLower = true
		case c >= '0' && c <= '9':
			hasDigit = true
		case c > 32 && c < 127:
			hasSpecial = true
		}
	}
	categories := 0
	if hasUpper {
		categories++
	}
	if hasLower {
		categories++
	}
	if hasDigit {
		categories++
	}
	if hasSpecial {
		categories++
	}
	if categories < 3 {
		return "需同时包含大写字母、小写字母、数字、特殊字符中的至少 3 类"
	}
	if _, banned := commonWeakPasswords[password]; banned {
		return "该密码在常见弱口令列表中,SIP 注册接口易被暴力破解"
	}
	// 检测简单顺序: 12345678..., abcdefgh... 之类
	if isSequential(password) {
		return "密码过于规律,请使用更随机的组合"
	}
	return ""
}

// isSequential 判断是否为纯顺序序列 (12345678... 或 abcdefgh...).
// 只当整个密码由单一顺序构成时返回 true,不影响随机密码里偶然出现的短顺序片段.
func isSequential(password string) bool {
	if len(password) < 8 {
		return false
	}
	ascending := true
	descending := true
	for i := 1; i < len(password); i++ {
		if password[i] != password[i-1]+1 {
			ascending = false
		}
		if password[i] != password[i-1]-1 {
			descending = false
		}
		if !ascending && !descending {
			return false
		}
	}
	return true
}

func validMediaIP(value string) bool {
	ip := net.ParseIP(value)
	return ip != nil && !ip.IsUnspecified() && !ip.IsMulticast()
}

// sdpIPRejectionReason 返回空字符串表示 sdpIp 可用,否则返回给用户看的原因。
//
// 三类拒绝,分别对应三种"配了但设备推不上流"的形态:
//
//   - 空:字段必填,不填就没有可下发给设备的收流地址。
//   - 回环 (127.0.0.0/8、::1)/ 未指定 (0.0.0.0、::):设备拿到后会把 RTP 推向
//     平台自己或广播地址,必然收不到流。
//   - 单一标签主机名(如 Docker 容器名 polaris-media):设备侧无法解析,
//     连"推向自己"都做不到,直接丢弃。
//
// 刻意接受的是**多标签域名**(如 media.example.com):GB28181 允许 SDP 写域名,
// WVP 也支持(`MediaConfig.getSdpIp` 会做 DNS 解析)。
func sdpIPRejectionReason(value string) string {
	host := strings.TrimSpace(value)
	if host == "" {
		return "必填：设备按此地址回推 RTP 流，不填则无法点播"
	}
	if ip := net.ParseIP(host); ip != nil {
		switch {
		case ip.IsUnspecified():
			return "不能是 0.0.0.0 或 ::，设备无法向该地址回推 RTP 流"
		case ip.IsLoopback():
			return "不能是 127.0.0.1 这类回环地址，否则设备会把 RTP 推向平台自身，表现为注册成功但没有画面"
		}
		return ""
	}
	if len(strings.Split(strings.TrimSuffix(host, "."), ".")) < 2 {
		return "必须是 IP 或可解析的域名，不能只写主机名（如容器名），设备无法解析"
	}
	if !validMediaHost(host) {
		return "必须是不带协议、端口和路径的 IP 或域名"
	}
	return ""
}

func validMediaHost(value string) bool {
	if net.ParseIP(value) != nil {
		return validMediaIP(value)
	}
	if len(value) > 253 || value == "" {
		return false
	}
	value = strings.TrimSuffix(value, ".")
	if value == "" {
		return false
	}
	if asciiDigits(strings.ReplaceAll(value, ".", "")) {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
