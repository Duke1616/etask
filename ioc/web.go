package ioc

import (
	"context"
	"net"
	"time"

	"github.com/Duke1616/eiam/pkg/web/capability"
	"github.com/Duke1616/eiam/pkg/web/capability/syncer"
	"github.com/Duke1616/eiam/pkg/web/middleware"
	"github.com/Duke1616/eiam/pkg/web/sdk"
	artifactWeb "github.com/Duke1616/etask/internal/web/artifact"
	codeassistWeb "github.com/Duke1616/etask/internal/web/codeassist"
	codebookWeb "github.com/Duke1616/etask/internal/web/codebook"
	"github.com/Duke1616/etask/internal/web/manager"
	poolWeb "github.com/Duke1616/etask/internal/web/pool"
	previewWeb "github.com/Duke1616/etask/internal/web/preview"
	resourceWeb "github.com/Duke1616/etask/internal/web/resource"
	runnerWeb "github.com/Duke1616/etask/internal/web/runner"
	variableWeb "github.com/Duke1616/etask/internal/web/variable"
	"github.com/gin-gonic/gin"
	"github.com/gotomicro/ego/core/elog"
	"github.com/gotomicro/ego/server/egin"
)

func InitGinWebServer(mdls []gin.HandlerFunc, sdk *sdk.SDK,
	s syncer.Syncer, providers []capability.PermissionProvider,
	taskHdl *manager.Handler, codebookHdl *codebookWeb.Handler, artifactHdl *artifactWeb.Handler,
	codeassistHdl *codeassistWeb.Handler,
	previewHdl *previewWeb.Handler,
	runnerHdl *runnerWeb.Handler, variableHdl *variableWeb.Handler,
	poolAdminHdl *poolWeb.AdminHandler,
	resourceHdl *resourceWeb.Handler, listener net.Listener) *egin.Component {

	server := egin.Load("server.egin").Build(egin.WithListener(listener))
	// 开启 ContextWithFallback：使 ctx.Context.Value() 自动 fallback 到 ctx.Request.Context().Value()
	server.Engine.ContextWithFallback = true
	server.Use(mdls...)

	// 登录闸与能力判定闸由 SDK 按 Public / Identity / Authorized 三层统一挂载，
	// 受控路由漏绑能力时启动即 panic，不再静默放行
	routes := sdk.MountRoutes(server.Engine, func(r *capability.Routes) {
		r.MountHandlers(taskHdl, codebookHdl, artifactHdl, codeassistHdl, previewHdl,
			runnerHdl, variableHdl, poolAdminHdl, resourceHdl)
	})

	// 异步启动 EIAM 资产注册控制器
	go func() {
		// 延迟执行，确保路由完全就绪
		time.Sleep(time.Second)

		if err := s.WithOption(
			capability.WithPermissions(providers...),
			capability.WithRouteRegistry(routes),
		).Sync(context.Background()); err != nil {
			elog.Error("EIAM 资产注册控制器启动失败", elog.FieldErr(err))
		}
	}()

	return server
}

func InitGinMiddlewares() []gin.HandlerFunc {
	return []gin.HandlerFunc{
		middleware.AccessLogger(),
		middleware.NewCorsBuilder().Build(),
	}
}
