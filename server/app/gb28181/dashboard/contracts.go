package dashboard

import (
	"errors"
	"fmt"
	"math"
)

// ⛔⛔ 这里必须与 web/src/views/home/dashboardRegistry.ts 的 DASHBOARD_SCHEMA_VERSION
// 以及 DASHBOARD_WIDGET_REGISTRY 的几何与 min/max **完全一致**。
// 前端提交的 schemaVersion 只要大于这个数，NormalizeLayout 就报
// "unsupported dashboard schema version"，用户点保存布局必然 400。
// 踩过：2026-09-02 的 b837f81f 只动前端（7→8 + 右侧三张卡重新排布），后端没跟
// ⇒ 保存布局一直 400，直到对上方才恢复。跨端一致性由 registry_parity_test.go 守住。
const CurrentSchemaVersion = 8

type SectionStatus string

const (
	StatusOK          SectionStatus = "ok"
	StatusEmpty       SectionStatus = "empty"
	StatusForbidden   SectionStatus = "forbidden"
	StatusDisabled    SectionStatus = "disabled"
	StatusUnavailable SectionStatus = "unavailable"
	StatusStale       SectionStatus = "stale"
	StatusPartial     SectionStatus = "partial"
)

type Coverage string

const (
	CoverageComplete   Coverage = "complete"
	CoveragePartial    Coverage = "partial"
	CoverageNotStarted Coverage = "not_started"
)

type ScopeType string

const (
	ScopeUserVisible ScopeType = "user-visible"
	ScopePlatform    ScopeType = "platform"
	ScopeNode        ScopeType = "node"
)

type Scope struct {
	Type   ScopeType `json:"type"`
	NodeID int64     `json:"nodeId,omitempty"`
}

type SectionEnvelope[T any] struct {
	Status   SectionStatus `json:"status"`
	AsOf     string        `json:"asOf"`
	Scope    Scope         `json:"scope"`
	Coverage Coverage      `json:"coverage"`
	Data     T             `json:"data"`
}

type WidgetLayout struct {
	ID       string         `json:"id"`
	X        int            `json:"x"`
	Y        int            `json:"y"`
	W        int            `json:"w"`
	H        int            `json:"h"`
	Visible  bool           `json:"visible"`
	Settings map[string]any `json:"settings"`
}

type Layout struct {
	SchemaVersion int            `json:"schemaVersion"`
	Widgets       []WidgetLayout `json:"widgets"`
}

type WidgetDefinition struct {
	ID   string
	MinW int
	MaxW int
	MinH int
	MaxH int
	Base WidgetLayout
}

var widgetDefinitions = []WidgetDefinition{
	widget("sip-rpm", 0, 0, 4, 2, true, 3, 7, 2, 3),
	widget("sip-today", 4, 0, 4, 2, true, 3, 7, 2, 3),
	widget("play-success-24h", 8, 0, 4, 2, true, 3, 7, 2, 3),
	widget("media-traffic-today", 12, 0, 4, 2, true, 3, 7, 2, 3),
	widget("media-runtime", 16, 0, 4, 2, true, 3, 7, 2, 3),
	widget("media-rate", 0, 2, 12, 4, true, 10, 20, 4, 8),
	widget("device-online-rate", 12, 2, 4, 4, true, 3, 7, 3, 7),
	widget("channel-online-rate", 16, 2, 4, 4, true, 3, 7, 3, 7),
	widget("active-stream-ranking", 0, 14, 14, 4, false, 7, 20, 3, 7),
	widget("media-node-health", 12, 6, 8, 4, true, 5, 10, 3, 7),
	widget("sip-monitor", 0, 6, 12, 7, true, 10, 20, 4, 8),
	widget("platform-info", 12, 10, 8, 3, true, 6, 10, 2, 3),
}

var legacyWidgetDefaults = map[string]WidgetLayout{
	"sip-rpm":               {ID: "sip-rpm", X: 0, Y: 0, W: 2, H: 2, Visible: true},
	"sip-today":             {ID: "sip-today", X: 2, Y: 0, W: 2, H: 2, Visible: true},
	"play-success-24h":      {ID: "play-success-24h", X: 4, Y: 0, W: 2, H: 2, Visible: true},
	"media-traffic-today":   {ID: "media-traffic-today", X: 6, Y: 0, W: 2, H: 2, Visible: false},
	"media-runtime":         {ID: "media-runtime", X: 8, Y: 0, W: 4, H: 2, Visible: true},
	"sip-monitor":           {ID: "sip-monitor", X: 0, Y: 2, W: 8, H: 5, Visible: true},
	"device-online-rate":    {ID: "device-online-rate", X: 8, Y: 2, W: 2, H: 5, Visible: true},
	"channel-online-rate":   {ID: "channel-online-rate", X: 10, Y: 2, W: 2, H: 5, Visible: true},
	"media-rate":            {ID: "media-rate", X: 0, Y: 7, W: 8, H: 4, Visible: true},
	"media-node-health":     {ID: "media-node-health", X: 8, Y: 7, W: 4, H: 4, Visible: true},
	"active-stream-ranking": {ID: "active-stream-ranking", X: 0, Y: 11, W: 12, H: 4, Visible: true},
}

var schema2WidgetDefaults = map[string]WidgetLayout{
	"sip-rpm":               {ID: "sip-rpm", X: 0, Y: 0, W: 4, H: 2, Visible: true},
	"sip-today":             {ID: "sip-today", X: 4, Y: 0, W: 4, H: 2, Visible: true},
	"play-success-24h":      {ID: "play-success-24h", X: 8, Y: 0, W: 4, H: 2, Visible: true},
	"device-online-rate":    {ID: "device-online-rate", X: 12, Y: 0, W: 4, H: 2, Visible: true},
	"channel-online-rate":   {ID: "channel-online-rate", X: 16, Y: 0, W: 4, H: 2, Visible: true},
	"media-traffic-today":   {ID: "media-traffic-today", X: 0, Y: 15, W: 4, H: 2, Visible: false},
	"media-runtime":         {ID: "media-runtime", X: 14, Y: 2, W: 6, H: 5, Visible: true},
	"sip-monitor":           {ID: "sip-monitor", X: 0, Y: 2, W: 14, H: 5, Visible: true},
	"media-rate":            {ID: "media-rate", X: 0, Y: 7, W: 14, H: 4, Visible: true},
	"media-node-health":     {ID: "media-node-health", X: 14, Y: 7, W: 6, H: 4, Visible: true},
	"active-stream-ranking": {ID: "active-stream-ranking", X: 0, Y: 11, W: 20, H: 4, Visible: true},
}

var schema3WidgetDefaults = map[string]WidgetLayout{
	"sip-rpm":               {ID: "sip-rpm", X: 0, Y: 0, W: 4, H: 3, Visible: true},
	"sip-today":             {ID: "sip-today", X: 4, Y: 0, W: 4, H: 3, Visible: true},
	"play-success-24h":      {ID: "play-success-24h", X: 8, Y: 0, W: 4, H: 3, Visible: true},
	"media-traffic-today":   {ID: "media-traffic-today", X: 12, Y: 0, W: 4, H: 3, Visible: true},
	"media-runtime":         {ID: "media-runtime", X: 16, Y: 0, W: 4, H: 3, Visible: true},
	"media-rate":            {ID: "media-rate", X: 0, Y: 3, W: 12, H: 5, Visible: true},
	"device-online-rate":    {ID: "device-online-rate", X: 12, Y: 3, W: 4, H: 5, Visible: true},
	"channel-online-rate":   {ID: "channel-online-rate", X: 16, Y: 3, W: 4, H: 5, Visible: true},
	"active-stream-ranking": {ID: "active-stream-ranking", X: 0, Y: 8, W: 14, H: 4, Visible: true},
	"media-node-health":     {ID: "media-node-health", X: 14, Y: 8, W: 6, H: 4, Visible: true},
	"sip-monitor":           {ID: "sip-monitor", X: 0, Y: 12, W: 14, H: 5, Visible: false},
}

var schema4WidgetDefaults = map[string]WidgetLayout{
	"sip-rpm":               {ID: "sip-rpm", X: 0, Y: 0, W: 4, H: 2, Visible: true},
	"sip-today":             {ID: "sip-today", X: 4, Y: 0, W: 4, H: 2, Visible: true},
	"play-success-24h":      {ID: "play-success-24h", X: 8, Y: 0, W: 4, H: 2, Visible: true},
	"media-traffic-today":   {ID: "media-traffic-today", X: 12, Y: 0, W: 4, H: 2, Visible: true},
	"media-runtime":         {ID: "media-runtime", X: 16, Y: 0, W: 4, H: 2, Visible: true},
	"media-rate":            {ID: "media-rate", X: 0, Y: 2, W: 12, H: 4, Visible: true},
	"device-online-rate":    {ID: "device-online-rate", X: 12, Y: 2, W: 4, H: 4, Visible: true},
	"channel-online-rate":   {ID: "channel-online-rate", X: 16, Y: 2, W: 4, H: 4, Visible: true},
	"active-stream-ranking": {ID: "active-stream-ranking", X: 0, Y: 6, W: 14, H: 4, Visible: false},
	"media-node-health":     {ID: "media-node-health", X: 14, Y: 6, W: 6, H: 4, Visible: false},
	"sip-monitor":           {ID: "sip-monitor", X: 0, Y: 10, W: 14, H: 5, Visible: false},
}

var schema5WidgetDefaults = map[string]WidgetLayout{
	"sip-rpm":               {ID: "sip-rpm", X: 0, Y: 0, W: 4, H: 2, Visible: true},
	"sip-today":             {ID: "sip-today", X: 4, Y: 0, W: 4, H: 2, Visible: true},
	"play-success-24h":      {ID: "play-success-24h", X: 8, Y: 0, W: 4, H: 2, Visible: true},
	"media-traffic-today":   {ID: "media-traffic-today", X: 12, Y: 0, W: 4, H: 2, Visible: true},
	"media-runtime":         {ID: "media-runtime", X: 16, Y: 0, W: 4, H: 2, Visible: true},
	"media-rate":            {ID: "media-rate", X: 0, Y: 2, W: 12, H: 4, Visible: true},
	"device-online-rate":    {ID: "device-online-rate", X: 12, Y: 2, W: 4, H: 4, Visible: true},
	"channel-online-rate":   {ID: "channel-online-rate", X: 16, Y: 2, W: 4, H: 4, Visible: true},
	"active-stream-ranking": {ID: "active-stream-ranking", X: 0, Y: 11, W: 14, H: 4, Visible: false},
	"media-node-health":     {ID: "media-node-health", X: 14, Y: 11, W: 6, H: 4, Visible: false},
	"sip-monitor":           {ID: "sip-monitor", X: 0, Y: 6, W: 12, H: 5, Visible: true},
	"platform-info":         {ID: "platform-info", X: 12, Y: 6, W: 8, H: 2, Visible: true},
}

var schema6WidgetDefaults = map[string]WidgetLayout{
	"sip-rpm":               {ID: "sip-rpm", X: 0, Y: 0, W: 4, H: 2, Visible: true},
	"sip-today":             {ID: "sip-today", X: 4, Y: 0, W: 4, H: 2, Visible: true},
	"play-success-24h":      {ID: "play-success-24h", X: 8, Y: 0, W: 4, H: 2, Visible: true},
	"media-traffic-today":   {ID: "media-traffic-today", X: 12, Y: 0, W: 4, H: 2, Visible: true},
	"media-runtime":         {ID: "media-runtime", X: 16, Y: 0, W: 4, H: 2, Visible: true},
	"media-rate":            {ID: "media-rate", X: 0, Y: 2, W: 12, H: 4, Visible: true},
	"device-online-rate":    {ID: "device-online-rate", X: 12, Y: 2, W: 4, H: 4, Visible: true},
	"channel-online-rate":   {ID: "channel-online-rate", X: 16, Y: 2, W: 4, H: 4, Visible: true},
	"active-stream-ranking": {ID: "active-stream-ranking", X: 0, Y: 13, W: 14, H: 4, Visible: false},
	"media-node-health":     {ID: "media-node-health", X: 12, Y: 6, W: 8, H: 4, Visible: true},
	"sip-monitor":           {ID: "sip-monitor", X: 0, Y: 6, W: 12, H: 7, Visible: true},
	"platform-info":         {ID: "platform-info", X: 12, Y: 10, W: 8, H: 3, Visible: true},
}

// schema7WidgetDefaults 是 schema 8 之前那一版默认布局（2026-09-02 b837f81f 之前）。
// 存在的意义只有一个：判断「用户的布局还是不是默认值」。是默认值 ⇒ 直接抄新的 Base，
// 让右侧三张卡跟着新版排版一起收紧；用户自己调过 ⇒ 保留他的位置只做列宽换算。
var schema7WidgetDefaults = map[string]WidgetLayout{
	"sip-rpm":               {ID: "sip-rpm", X: 0, Y: 0, W: 4, H: 2, Visible: true},
	"sip-today":             {ID: "sip-today", X: 4, Y: 0, W: 4, H: 2, Visible: true},
	"play-success-24h":      {ID: "play-success-24h", X: 8, Y: 0, W: 4, H: 2, Visible: true},
	"media-traffic-today":   {ID: "media-traffic-today", X: 12, Y: 0, W: 4, H: 2, Visible: true},
	"media-runtime":         {ID: "media-runtime", X: 16, Y: 0, W: 4, H: 2, Visible: true},
	"media-rate":            {ID: "media-rate", X: 0, Y: 2, W: 12, H: 4, Visible: true},
	"device-online-rate":    {ID: "device-online-rate", X: 12, Y: 2, W: 4, H: 4, Visible: true},
	"channel-online-rate":   {ID: "channel-online-rate", X: 16, Y: 2, W: 4, H: 4, Visible: true},
	"active-stream-ranking": {ID: "active-stream-ranking", X: 0, Y: 14, W: 14, H: 4, Visible: false},
	"media-node-health":     {ID: "media-node-health", X: 12, Y: 6, W: 8, H: 5, Visible: true},
	"sip-monitor":           {ID: "sip-monitor", X: 0, Y: 6, W: 12, H: 8, Visible: true},
	"platform-info":         {ID: "platform-info", X: 12, Y: 11, W: 8, H: 3, Visible: true},
}

func widget(id string, x, y, w, h int, visible bool, minW, maxW, minH, maxH int) WidgetDefinition {
	return WidgetDefinition{
		ID: id, MinW: minW, MaxW: maxW, MinH: minH, MaxH: maxH,
		Base: WidgetLayout{ID: id, X: x, Y: y, W: w, H: h, Visible: visible, Settings: map[string]any{}},
	}
}

func DefaultLayout() Layout {
	result := Layout{SchemaVersion: CurrentSchemaVersion, Widgets: make([]WidgetLayout, 0, len(widgetDefinitions))}
	for _, definition := range widgetDefinitions {
		result.Widgets = append(result.Widgets, cloneWidget(definition.Base))
	}
	return result
}

func NormalizeLayout(layout Layout) (Layout, error) {
	if layout.SchemaVersion < 0 || layout.SchemaVersion > CurrentSchemaVersion {
		return Layout{}, fmt.Errorf("unsupported dashboard schema version %d", layout.SchemaVersion)
	}

	definitions := make(map[string]WidgetDefinition, len(widgetDefinitions))
	for _, definition := range widgetDefinitions {
		definitions[definition.ID] = definition
	}
	seen := make(map[string]bool, len(layout.Widgets))
	normalized := Layout{SchemaVersion: CurrentSchemaVersion, Widgets: make([]WidgetLayout, 0, len(widgetDefinitions))}
	for _, item := range layout.Widgets {
		definition, ok := definitions[item.ID]
		if !ok {
			return Layout{}, fmt.Errorf("unknown dashboard widget %q", item.ID)
		}
		if seen[item.ID] {
			return Layout{}, fmt.Errorf("duplicate dashboard widget %q", item.ID)
		}
		if layout.SchemaVersion < CurrentSchemaVersion {
			item = migrateLegacyWidget(item, definition, layout.SchemaVersion)
		}
		if err := validateWidget(item, definition); err != nil {
			return Layout{}, err
		}
		seen[item.ID] = true
		normalized.Widgets = append(normalized.Widgets, cloneWidget(item))
	}
	for _, definition := range widgetDefinitions {
		if !seen[definition.ID] {
			normalized.Widgets = append(normalized.Widgets, cloneWidget(definition.Base))
		}
	}
	return normalized, nil
}

func migrateLegacyWidget(item WidgetLayout, definition WidgetDefinition, schemaVersion int) WidgetLayout {
	defaults, sourceColumns := legacyWidgetDefaults, 12
	switch schemaVersion {
	case 7:
		defaults, sourceColumns = schema7WidgetDefaults, 20
	case 6:
		defaults, sourceColumns = schema6WidgetDefaults, 20
	case 5:
		defaults, sourceColumns = schema5WidgetDefaults, 20
	case 4:
		defaults, sourceColumns = schema4WidgetDefaults, 20
	case 3:
		defaults, sourceColumns = schema3WidgetDefaults, 20
	case 2:
		defaults, sourceColumns = schema2WidgetDefaults, 20
	}
	legacy, matchesDefault := defaults[item.ID]
	if matchesDefault && sameWidgetPlacement(item, legacy) {
		migrated := cloneWidget(definition.Base)
		migrated.Settings = item.Settings
		return migrated
	}
	migrated := cloneWidget(item)
	migrated.X = int(math.Round(float64(item.X) * 20 / float64(sourceColumns)))
	migrated.W = int(math.Round(float64(item.W) * 20 / float64(sourceColumns)))
	if migrated.W < definition.MinW {
		migrated.W = definition.MinW
	}
	if migrated.W > definition.MaxW {
		migrated.W = definition.MaxW
	}
	if migrated.H < definition.MinH {
		migrated.H = definition.MinH
	}
	if migrated.H > definition.MaxH {
		migrated.H = definition.MaxH
	}
	if migrated.X+migrated.W > 20 {
		migrated.X = 20 - migrated.W
	}
	return migrated
}

func sameWidgetPlacement(item, expected WidgetLayout) bool {
	return item.X == expected.X && item.Y == expected.Y && item.W == expected.W && item.H == expected.H && item.Visible == expected.Visible
}

func validateWidget(item WidgetLayout, definition WidgetDefinition) error {
	if item.X < 0 || item.Y < 0 || item.W < definition.MinW || item.W > definition.MaxW || item.H < definition.MinH || item.H > definition.MaxH {
		return fmt.Errorf("invalid geometry for dashboard widget %q", item.ID)
	}
	if item.X+item.W > 20 {
		return fmt.Errorf("dashboard widget %q exceeds 20 columns", item.ID)
	}
	if len(item.Settings) != 0 {
		return errors.New("dashboard widget settings are not supported")
	}
	return nil
}

func cloneWidget(item WidgetLayout) WidgetLayout {
	clone := item
	clone.Settings = make(map[string]any, len(item.Settings))
	for key, value := range item.Settings {
		clone.Settings[key] = value
	}
	return clone
}
