package adapters

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	catalogruntime "uvplatform.com/uvp-gb28181/app/openapi/catalog/runtime"
	"uvplatform.com/uvp-gb28181/app/openapi/contracts"
	"uvplatform.com/uvp-gb28181/app/openapi/resource"
)

type ingressPullStub struct {
	listQuery IngressPullQuery
	create    IngressPullCreate
	patch     IngressPullPatch
	enabled   bool
	id        uint64
	calls     int
	err       error
}

func (s *ingressPullStub) ListPullProxies(_ context.Context, _ resource.DepartmentScope, query IngressPullQuery) (IngressPage[IngressPullView], error) {
	s.calls++
	s.listQuery = query
	return IngressPage[IngressPullView]{Page: query.Page, PageSize: query.PageSize}, s.err
}

func (s *ingressPullStub) GetPullProxy(_ context.Context, _ resource.DepartmentScope, id uint64) (IngressPullView, error) {
	s.calls++
	s.id = id
	return IngressPullView{ID: "1"}, s.err
}

func (s *ingressPullStub) CreatePullProxy(_ context.Context, _ resource.DepartmentScope, input IngressPullCreate) (IngressPullView, error) {
	s.calls++
	s.create = input
	return IngressPullView{ID: "1"}, s.err
}

func (s *ingressPullStub) UpdatePullProxy(_ context.Context, _ resource.DepartmentScope, id uint64, patch IngressPullPatch) (IngressPullView, error) {
	s.calls++
	s.id, s.patch = id, patch
	return IngressPullView{ID: "1"}, s.err
}

func (s *ingressPullStub) SetPullProxyEnabled(_ context.Context, _ resource.DepartmentScope, id uint64, enabled bool) (IngressPullView, error) {
	s.calls++
	s.id, s.enabled = id, enabled
	return IngressPullView{ID: "1"}, s.err
}

func (s *ingressPullStub) StartPullProxy(_ context.Context, _ resource.DepartmentScope, id uint64) (IngressPullView, error) {
	s.calls++
	s.id = id
	return IngressPullView{ID: "1"}, s.err
}

func (s *ingressPullStub) StopPullProxy(_ context.Context, _ resource.DepartmentScope, id uint64) (IngressPullView, error) {
	s.calls++
	s.id = id
	return IngressPullView{ID: "1"}, s.err
}

func (s *ingressPullStub) DeletePullProxy(_ context.Context, _ resource.DepartmentScope, id uint64) error {
	s.calls++
	s.id = id
	return s.err
}

type ingressPushStub struct {
	listQuery IngressPushQuery
	create    IngressPushCreate
	patch     IngressPushPatch
	id        uint64
	calls     int
	err       error
}

func (s *ingressPushStub) ListPushIngests(_ context.Context, _ resource.DepartmentScope, query IngressPushQuery) (IngressPage[IngressPushView], error) {
	s.calls++
	s.listQuery = query
	return IngressPage[IngressPushView]{Page: query.Page, PageSize: query.PageSize}, s.err
}

func (s *ingressPushStub) GetPushIngest(_ context.Context, _ resource.DepartmentScope, id uint64) (IngressPushView, error) {
	s.calls++
	s.id = id
	return IngressPushView{ID: "2"}, s.err
}

func (s *ingressPushStub) CreatePushIngest(_ context.Context, _ resource.DepartmentScope, input IngressPushCreate) (IngressPushView, error) {
	s.calls++
	s.create = input
	return IngressPushView{ID: "2"}, s.err
}

func (s *ingressPushStub) UpdatePushIngest(_ context.Context, _ resource.DepartmentScope, id uint64, patch IngressPushPatch) (IngressPushView, error) {
	s.calls++
	s.id, s.patch = id, patch
	return IngressPushView{ID: "2"}, s.err
}

func (s *ingressPushStub) ResetPushIngestSecret(_ context.Context, _ resource.DepartmentScope, id uint64) (IngressPushView, error) {
	s.calls++
	s.id = id
	return IngressPushView{ID: "2"}, s.err
}

func (s *ingressPushStub) StopPushIngestStream(_ context.Context, _ resource.DepartmentScope, id uint64) (IngressPushStopResult, error) {
	s.calls++
	s.id = id
	return IngressPushStopResult{ID: "2", Closed: true}, s.err
}

func (s *ingressPushStub) DeletePushIngest(_ context.Context, _ resource.DepartmentScope, id uint64) error {
	s.calls++
	s.id = id
	return s.err
}

type ingressFixture struct {
	pullStub *ingressPullStub
	pushStub *ingressPushStub
	byScope  map[string]catalogruntime.Adapter
}

func newIngressFixture(t *testing.T) *ingressFixture {
	t.Helper()
	pull := &ingressPullStub{}
	push := &ingressPushStub{}
	byScope := make(map[string]catalogruntime.Adapter, 15)
	for _, registration := range NewIngressAdapterRegistrations(pull, push) {
		for _, operation := range contracts.Operations() {
			if operation.AdapterKey == registration.Key {
				byScope[operation.Scope] = registration.Adapter
			}
		}
	}
	require.Len(t, byScope, 15, "15 个适配器必须都能对回契约操作")
	return &ingressFixture{pullStub: pull, pushStub: push, byScope: byScope}
}

func ingressRequest() Request {
	return Request{
		ClientID:      7,
		ResourceScope: resource.DepartmentScope{OwnerDeptID: 10, DataScope: resource.DataScopeDepartment},
	}
}

func (f *ingressFixture) run(t *testing.T, scope, method string, params map[string]string, query map[string]string, body string) (any, error) {
	t.Helper()
	req := ingressRequest()
	req.Query = query
	return f.runRequest(t, scope, method, params, req, body)
}

func (f *ingressFixture) runRequest(t *testing.T, scope, method string, params map[string]string, req Request, body string) (any, error) {
	t.Helper()
	adapter := f.byScope[scope]
	require.NotNil(t, adapter, scope)
	invocation := catalogruntime.Invocation{
		Scope: scope, Method: method, Params: params, Query: req.Query, Value: req,
	}
	if body != "" {
		invocation.Body = []byte(body)
	}
	return adapter.Execute(context.Background(), invocation)
}

func TestIngressAdaptersMapListFilters(t *testing.T) {
	fixture := newIngressFixture(t)
	// 分页由 gateway 解析后放进 Request.List，筛选条件走 Query，两者都来自同一份
	// metadata，这里按生产形状一起给。
	pullRequest := ingressRequest()
	pullRequest.Query = map[string]string{"keyword": "门店", "nodeId": "2", "state": "offline", "page": "2", "pageSize": "10"}
	pullRequest.List = ListOptions{Page: 2, PageSize: 10, Keyword: "门店"}
	_, err := fixture.runRequest(t, contracts.IngressPullListScope, "GET", nil, pullRequest, "")
	require.NoError(t, err)
	require.Equal(t, IngressPullQuery{Keyword: "门店", NodeID: 2, State: "offline", Page: 2, PageSize: 10}, fixture.pullStub.listQuery)

	pushRequest := ingressRequest()
	pushRequest.Query = map[string]string{"keyword": "大门", "nodeId": "3"}
	pushRequest.List = ListOptions{Page: 1, PageSize: 20, Keyword: "大门"}
	_, err = fixture.runRequest(t, contracts.IngressPushListScope, "GET", nil, pushRequest, "")
	require.NoError(t, err)
	require.Equal(t, IngressPushQuery{Keyword: "大门", NodeID: 3, Page: 1, PageSize: 20}, fixture.pushStub.listQuery)
}

func TestIngressAdaptersRejectUnknownListFilters(t *testing.T) {
	fixture := newIngressFixture(t)
	for _, query := range []map[string]string{
		{"state": "paused"},
		{"nodeId": "0"},
		{"nodeId": "02"},
		{"nodeId": "abc"},
	} {
		_, err := fixture.run(t, contracts.IngressPullListScope, "GET", nil, query, "")
		require.ErrorIs(t, err, ErrInvalidRequest, "%v", query)
	}
	require.Zero(t, fixture.pullStub.calls)
}

func TestIngressAdaptersValidateThePrimaryKeyBeforeCallingTheService(t *testing.T) {
	fixture := newIngressFixture(t)
	for _, params := range []map[string]string{
		{},
		{"id": ""},
		{"id": "0"},
		{"id": "01"},
		{"id": "abc"},
		{"id": "-1"},
		{"id": "123456789012345678901"},
		{"id": "1", "extra": "2"},
	} {
		_, err := fixture.run(t, contracts.IngressPullInfoScope, "GET", params, nil, "")
		require.ErrorIs(t, err, ErrInvalidRequest, "%v", params)
	}
	require.Zero(t, fixture.pullStub.calls)

	_, err := fixture.run(t, contracts.IngressPullInfoScope, "GET", map[string]string{"id": "12"}, nil, "")
	require.NoError(t, err)
	require.Equal(t, uint64(12), fixture.pullStub.id)
}

func TestIngressAdaptersRequireConfirmationForDelete(t *testing.T) {
	fixture := newIngressFixture(t)
	for _, body := range []string{"", `{}`, `{"confirmed":false}`, `{"confirmed":"true"}`, `{"confirmed":true,"extra":1}`} {
		_, err := fixture.run(t, contracts.IngressPullDeleteScope, "POST", map[string]string{"id": "1"}, nil, body)
		require.ErrorIs(t, err, ErrInvalidRequest, body)
		_, err = fixture.run(t, contracts.IngressPushDeleteScope, "POST", map[string]string{"id": "2"}, nil, body)
		require.ErrorIs(t, err, ErrInvalidRequest, body)
	}
	require.Zero(t, fixture.pullStub.calls)
	require.Zero(t, fixture.pushStub.calls)

	data, err := fixture.run(t, contracts.IngressPullDeleteScope, "POST", map[string]string{"id": "1"}, nil, `{"confirmed":true}`)
	require.NoError(t, err)
	require.Equal(t, map[string]string{"id": "1"}, data)
	require.Equal(t, uint64(1), fixture.pullStub.id)
}

func TestIngressMediaAdaptersRejectAnyBody(t *testing.T) {
	fixture := newIngressFixture(t)
	for _, scope := range []string{
		contracts.IngressPullStartScope, contracts.IngressPullStopScope,
		contracts.IngressPushStopScope, contracts.IngressPushSecretScope,
	} {
		_, err := fixture.run(t, scope, "POST", map[string]string{"id": "1"}, nil, `{"force":true}`)
		require.ErrorIs(t, err, ErrInvalidRequest, scope)
		_, err = fixture.run(t, scope, "POST", map[string]string{"id": "1"}, nil, "")
		require.NoError(t, err, scope)
	}
	require.Equal(t, 4, fixture.pullStub.calls+fixture.pushStub.calls)
}

func TestIngressAdaptersRejectQueryOnWrites(t *testing.T) {
	fixture := newIngressFixture(t)
	_, err := fixture.run(t, contracts.IngressPullStartScope, "POST", map[string]string{"id": "1"}, map[string]string{"force": "1"}, "")
	require.ErrorIs(t, err, ErrInvalidRequest)
	require.Zero(t, fixture.pullStub.calls)
}

func TestIngressAdaptersRejectMethodAndScopeMismatch(t *testing.T) {
	fixture := newIngressFixture(t)
	_, err := fixture.run(t, contracts.IngressPullListScope, "POST", nil, nil, "{}")
	require.ErrorIs(t, err, ErrInvalidRequest)
	adapter := fixture.byScope[contracts.IngressPullListScope]
	_, err = adapter.Execute(context.Background(), catalogruntime.Invocation{
		Scope: contracts.IngressPushListScope, Method: "GET", Value: ingressRequest(),
	})
	require.ErrorIs(t, err, ErrInvalidRequest)
}

func TestIngressAdaptersRejectMissingScopeOrClient(t *testing.T) {
	fixture := newIngressFixture(t)
	adapter := fixture.byScope[contracts.IngressPullListScope]
	_, err := adapter.Execute(context.Background(), catalogruntime.Invocation{
		Scope: contracts.IngressPullListScope, Method: "GET",
		Value: Request{ClientID: 7},
	})
	require.ErrorIs(t, err, ErrNotFound, "缺少归属部门时按不存在处理，不能当成参数错误")

	_, err = adapter.Execute(context.Background(), catalogruntime.Invocation{
		Scope: contracts.IngressPullListScope, Method: "GET",
		Value: Request{ResourceScope: resource.DepartmentScope{OwnerDeptID: 10, DataScope: resource.DataScopeDepartment}},
	})
	require.ErrorIs(t, err, ErrInvalidRequest, "没有客户端身份不能落到任何业务面")
}

func TestIngressAdaptersDecodeCreateAndPatch(t *testing.T) {
	fixture := newIngressFixture(t)
	_, err := fixture.run(t, contracts.IngressPullCreateScope, "POST", nil, nil,
		`{"name":"门店","nodeId":2,"sourceUrl":"rtsp://192.0.2.10/1","timeoutSec":15,"noneReader":"ondemand"}`)
	require.NoError(t, err)
	require.Equal(t, "门店", fixture.pullStub.create.Name)
	require.Equal(t, int64(2), fixture.pullStub.create.NodeID)
	require.Equal(t, "rtsp://192.0.2.10/1", fixture.pullStub.create.SourceURL)
	require.NotNil(t, fixture.pullStub.create.TimeoutSec)
	require.Equal(t, 15, *fixture.pullStub.create.TimeoutSec)
	require.NotNil(t, fixture.pullStub.create.NoneReader)
	require.Equal(t, "ondemand", *fixture.pullStub.create.NoneReader)

	_, err = fixture.run(t, contracts.IngressPullUpdateScope, "POST", map[string]string{"id": "3"}, nil,
		`{"name":"改名"}`)
	require.NoError(t, err)
	require.Equal(t, uint64(3), fixture.pullStub.id)
	require.NotNil(t, fixture.pullStub.patch.Name)
	require.Equal(t, "改名", *fixture.pullStub.patch.Name)
	require.Nil(t, fixture.pullStub.patch.TimeoutSec, "未传的字段必须保持 nil，交给服务层保留原值")

	_, err = fixture.run(t, contracts.IngressPushUpdateScope, "POST", map[string]string{"id": "4"}, nil,
		`{"recordEnabled":true}`)
	require.NoError(t, err)
	require.Nil(t, fixture.pushStub.patch.Name)
	require.NotNil(t, fixture.pushStub.patch.RecordEnabled)
	require.True(t, *fixture.pushStub.patch.RecordEnabled)
}

func TestIngressAdaptersRejectMalformedWrites(t *testing.T) {
	fixture := newIngressFixture(t)
	// 这里只守「形状」：空体、类型不符、未知字段、重复键、null 值。
	// ⛔ 取值范围（timeoutSec 1~60、rtpType 0/1、noneReader 枚举、名称长度、
	// 源地址协议）由 management 层的 normalizePullProxyConfig / validatePullProxyName
	// 统一校验，adapter 再抄一遍会变成两处规则各自漂移。
	for _, body := range []string{``, `{}`, `{"nodeId":"2"}`, `{"name":null}`, `{"unknown":1}`, `{"name":"a","name":"b"}`} {
		_, err := fixture.run(t, contracts.IngressPullCreateScope, "POST", nil, nil, body)
		require.ErrorIs(t, err, ErrInvalidRequest, body)
	}
	require.Zero(t, fixture.pullStub.calls)

	// nodeId 的零值就是「平台自动选节点」：节点编号从 1 开始，0 不可能是一个
	// 真实节点，因此显式传 0 与不传等价，按自动选处理而不是报错。
	_, err := fixture.run(t, contracts.IngressPullCreateScope, "POST", nil, nil, `{"nodeId":0,"sourceUrl":"rtsp://192.0.2.10/1"}`)
	require.NoError(t, err)
	require.Equal(t, int64(0), fixture.pullStub.create.NodeID)
}

func TestIngressAdaptersRequireEnabledFlag(t *testing.T) {
	fixture := newIngressFixture(t)
	for _, body := range []string{``, `{}`, `{"enabled":null}`, `{"enabled":"true"}`} {
		_, err := fixture.run(t, contracts.IngressPullEnableScope, "POST", map[string]string{"id": "1"}, nil, body)
		require.ErrorIs(t, err, ErrInvalidRequest, body)
	}
	require.Zero(t, fixture.pullStub.calls)

	_, err := fixture.run(t, contracts.IngressPullEnableScope, "POST", map[string]string{"id": "1"}, nil, `{"enabled":false}`)
	require.NoError(t, err)
	require.False(t, fixture.pullStub.enabled)
}

// ⛔ 越权与不存在必须归一成同一个错误：区分开就能拿 id 枚举别的部门有哪些配置。
func TestIngressAdaptersNormalizeUnknownErrorsToUnavailable(t *testing.T) {
	fixture := newIngressFixture(t)
	for _, tc := range []struct {
		service error
		want    error
	}{
		{ErrNotFound, ErrNotFound},
		{ErrInvalidRequest, ErrInvalidRequest},
		{ErrConflict, ErrConflict},
		{errors.New("database is locked"), ErrUnavailable},
	} {
		fixture.pullStub.err = tc.service
		_, err := fixture.run(t, contracts.IngressPullInfoScope, "GET", map[string]string{"id": "1"}, nil, "")
		require.ErrorIs(t, err, tc.want, tc.service.Error())
	}
}

func TestIngressAdaptersExposeTheStreamStopResult(t *testing.T) {
	fixture := newIngressFixture(t)
	data, err := fixture.run(t, contracts.IngressPushStopScope, "POST", map[string]string{"id": "2"}, nil, "")
	require.NoError(t, err)
	result, ok := data.(IngressPushStopResult)
	require.True(t, ok)
	require.Equal(t, "2", result.ID)
	require.True(t, result.Closed)
}
