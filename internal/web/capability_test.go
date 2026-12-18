package web

import (
	"net/http"
	"testing"

	"github.com/Duke1616/eiam/pkg/web/capability"
	"github.com/Duke1616/etask/internal/web/artifact"
	"github.com/Duke1616/etask/internal/web/codeassist"
	"github.com/Duke1616/etask/internal/web/codebook"
	"github.com/Duke1616/etask/internal/web/manager"
	"github.com/Duke1616/etask/internal/web/pool"
	"github.com/Duke1616/etask/internal/web/preview"
	"github.com/Duke1616/etask/internal/web/resource"
	"github.com/Duke1616/etask/internal/web/runner"
	"github.com/Duke1616/etask/internal/web/variable"
	"github.com/gin-gonic/gin"
	"github.com/samber/lo"
)

// TestPrivateRouteCapabilityDeclarations 离线装配全部受控路由，守住两条契约：
// 每条私有路由都必须绑定能力声明（漏绑在新模式下会直接 panic），
// 以及静默（NoSync）权限点必须被某个上报权限 Needs 到，否则它永远不会进入策略引擎。
func TestPrivateRouteCapabilityDeclarations(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handlers := []capability.PrivateRouteHandler{
		artifact.NewHandler(nil),
		codeassist.NewHandler(nil),
		codebook.NewHandler(nil, nil, nil, nil),
		manager.NewHandler(nil, nil, nil, nil, nil),
		pool.NewAdminHandler(nil, nil),
		preview.NewHandler(nil),
		resource.NewHandler(nil),
		runner.NewHandler(nil),
		variable.NewHandler(nil),
	}

	deny := []gin.HandlerFunc{func(c *gin.Context) { c.AbortWithStatus(http.StatusForbidden) }}

	engine := gin.New()
	registry := capability.Mount(engine, capability.MountOptions{Identity: deny, Authorize: deny},
		func(r *capability.Routes) {
			r.MountHandlers(lo.Map(handlers,
				func(h capability.PrivateRouteHandler, _ int) any { return h })...)
		})

	syncedCodes := make(map[string]struct{})
	neededCodes := make(map[string]struct{})
	for _, handler := range handlers {
		for _, permission := range handler.ProvidePermissions() {
			if !permission.NoSync {
				syncedCodes[permission.Code] = struct{}{}
			}
			for _, need := range permission.Needs {
				neededCodes[need] = struct{}{}
			}
		}
	}

	routeByCode := make(map[string]string)
	for _, route := range engine.Routes() {
		info, exists := registry.Lookup(route.Method, route.Path)
		if !exists {
			t.Fatalf("私有路由 %s %s 缺少 capability 声明", route.Method, route.Path)
		}
		routeByCode[info.Code] = route.Path
	}

	for code, path := range routeByCode {
		if _, synced := syncedCodes[code]; synced {
			continue
		}
		if _, needed := neededCodes[code]; !needed {
			t.Errorf("NoSync 路由 %s (%s) 未被任何同步权限 Needs", path, code)
		}
	}
}
