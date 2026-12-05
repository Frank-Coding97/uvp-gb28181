package controllers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// 代理列表的筛选参数走白名单：拼错的参数名必须 400，不能被静默忽略。
func TestParseProxyListQueryValidatesFilters(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cases := []struct {
		name        string
		query       string
		wantKeyword string
		wantManaged string
		wantErr     bool
	}{
		{name: "无参数", query: ""},
		{name: "关键字去空白", query: "keyword=%20live%20", wantKeyword: "live"},
		{name: "来源 managed", query: "managed=managed", wantManaged: "managed"},
		{name: "来源 external", query: "managed=EXTERNAL", wantManaged: "external"},
		{name: "来源非法", query: "managed=whatever", wantErr: true},
		{name: "未知参数", query: "status=online", wantErr: true},
		{name: "关键字超长", query: "keyword=" + strings.Repeat("a", maxProxyKeywordRunes+1), wantErr: true},
		{name: "关键字为空串", query: "keyword=", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx.Request = httptest.NewRequest(http.MethodGet, "/?"+tc.query, nil)
			page, err := parseProxyListQuery(ctx)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantKeyword, page.Keyword)
			require.Equal(t, tc.wantManaged, page.Managed)
			require.Equal(t, 1, page.Page, "分页参数仍由 parsePageQuery 归一化")
		})
	}
}
