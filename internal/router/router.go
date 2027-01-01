package router

import (
	"crypto/subtle"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"qingye/server/internal/config"
	"qingye/server/internal/handlers"
	qingyemcp "qingye/server/internal/mcp"
	"qingye/server/internal/web"

	"github.com/gin-gonic/gin"
)

// Setup 注册路由与中间件（CORS、日志、Recovery 由 gin.Default 提供）
func Setup(r *gin.Engine, cfg *config.Config) {
	r.Use(corsMiddleware(cfg.CORSOrigins))
	// 配置了 QINGYE_TOKEN 才启用令牌校验（为空保持向后兼容）
	if cfg.Token != "" {
		r.Use(authMiddleware(cfg.Token))
	}
	// 照片静态目录
	r.Static("/uploads", cfg.UploadDir)
	// 健康检查
	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	// MCP（Streamable HTTP，无状态 JSON 响应）；鉴权由上面的令牌中间件统一把关
	r.Any("/mcp", gin.WrapH(qingyemcp.HTTPHandler(&qingyemcp.Deps{
		Config:       cfg,
		EnableWrites: cfg.MCPWrite,
	})))

	api := r.Group("/api")

	// 植物与房间
	plantH := handlers.NewPlantHandler(cfg)
	api.GET("/rooms", plantH.ListRooms)
	api.POST("/rooms", plantH.CreateRoom)
	api.PUT("/rooms/:id", plantH.UpdateRoom)
	api.DELETE("/rooms/:id", plantH.DeleteRoom)
	api.GET("/plants", plantH.ListPlants)
	api.POST("/plants", plantH.CreatePlant)
	api.GET("/plants/:id", plantH.GetPlant)
	api.PUT("/plants/:id", plantH.UpdatePlant)
	api.DELETE("/plants/:id", plantH.DeletePlant)
	api.GET("/plants/:id/care-guide", plantH.CareGuide)
	api.POST("/plants/:id/photo", plantH.UploadPlantPhoto)

	// 任务
	taskH := handlers.NewTaskHandler()
	api.GET("/tasks", taskH.List)
	api.GET("/tasks/today", taskH.Today)
	api.GET("/tasks/upcoming", taskH.Upcoming)
	api.POST("/tasks", taskH.Create)
	api.POST("/tasks/:id/done", taskH.Done)
	api.POST("/tasks/:id/postpone", taskH.Postpone)
	api.GET("/tasks/:id/logs", taskH.Logs)
	api.DELETE("/tasks/:id", taskH.Delete)

	// 统一养护时间线（聚合 task_logs 与人工养护）
	careH := handlers.NewCareLogHandler()
	api.GET("/care-logs", careH.List)
	api.POST("/care-logs", careH.Create)

	// 日记
	diaryH := handlers.NewDiaryHandler(cfg.UploadDir)
	api.GET("/diaries", diaryH.List)
	api.POST("/diaries", diaryH.Create)
	api.DELETE("/diaries/:id", diaryH.Delete)

	// 资料库
	libH := handlers.NewLibraryHandler(cfg)
	api.GET("/library", libH.Search)
	api.GET("/library/online", libH.SearchOnline)
	api.POST("/library/import", libH.ImportOnline)
	api.POST("/library/sync-popular", libH.SyncPopular)
	api.POST("/library/refresh-guide", libH.RefreshGuide)
	api.POST("/library/clear", libH.ClearLibrary)
	api.POST("/library/resync-and-translate", libH.ResyncAndTranslate)

	// 设置
	settingH := handlers.NewSettingHandler()
	api.GET("/settings", settingH.Get)
	api.PUT("/settings", settingH.Update)

	// 通知（apprise）
	notifyH := handlers.NewNotifyHandler()
	api.PUT("/settings/notify", notifyH.SaveNotify)
	api.PUT("/settings/digest-hour", notifyH.SaveDigestHour)
	api.POST("/notify/test", notifyH.Test)

	// 天气与智能养护
	weatherH := handlers.NewWeatherHandler()
	api.GET("/weather/current", weatherH.Current)
	api.GET("/weather/config", weatherH.GetConfig)
	api.PUT("/weather/config", weatherH.SaveConfig)
	api.GET("/weather/logs", weatherH.Logs)
	api.POST("/weather/refresh", weatherH.Refresh)

	// 批量导入（先预览后确认）
	importH := handlers.NewImportHandler()
	api.POST("/import/preview", importH.Preview)
	api.POST("/import/confirm", importH.Confirm)
	api.POST("/import/template-preview", importH.TemplatePreview)

	// 前端静态站点（SPA）：WEB_DIR 磁盘目录优先，否则 go:embed 内嵌产物
	serveWeb(r, cfg.WebDir)
}

// serveWeb 挂载 SPA 到根路径，非 /api、非 /uploads 的未知路由回退 index.html。
// 顺序：WEB_DIR 磁盘（有 index.html 时）→ go:embed 内嵌 → 都没有则只提供 API。
func serveWeb(r *gin.Engine, webDir string) {
	if dir := strings.TrimSpace(webDir); dir != "" && web.HasBuildDir(dir) {
		serveWebDir(r, dir)
		return
	}
	if web.HasBuild() {
		serveWebFS(r)
		return
	}
	// 无前端产物：纯 API，NoRoute 不注册
}

// serveWebDir 从磁盘目录托管（开发期或 WEB_DIR 覆盖）。
func serveWebDir(r *gin.Engine, webDir string) {
	index, err := os.ReadFile(filepath.Join(webDir, "index.html"))
	if err != nil {
		return
	}
	r.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api") || strings.HasPrefix(p, "/uploads") {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		clean := filepath.Clean(p)
		if clean != "/" && clean != "/index.html" {
			file := filepath.Join(webDir, clean)
			if info, err := os.Stat(file); err == nil && !info.IsDir() {
				c.File(file)
				return
			}
		}
		// 直接回写壳页：交给 http.FileServer/ServeFile 时 /index.html 会被
		// 301 重定向到 "./"，根路径因此陷入无限重定向循环。
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, "text/html; charset=utf-8", index)
	})
}

// serveWebFS 从 go:embed 内嵌产物托管（单二进制分发）。
func serveWebFS(r *gin.Engine) {
	serveWebFSys(r, web.FS())
}

// serveWebFSys 按给定文件系统托管前端产物，便于测试注入。
func serveWebFSys(r *gin.Engine, fsys fs.FS) {
	index, err := fs.ReadFile(fsys, "index.html")
	if err != nil {
		return
	}
	fileServer := http.FileServer(http.FS(fsys))
	r.NoRoute(func(c *gin.Context) {
		p := c.Request.URL.Path
		if strings.HasPrefix(p, "/api") || strings.HasPrefix(p, "/uploads") {
			c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
			return
		}
		name := strings.TrimPrefix(path.Clean(p), "/")
		if name == "" || name == "." || name == "index.html" {
			// 根路径与 /index.html 直接回写壳页：交给 http.FileServer 会因
			// /index.html 被 301 重定向到 "./" 而形成无限循环。
			c.Header("Cache-Control", "no-cache")
			c.Data(http.StatusOK, "text/html; charset=utf-8", index)
			return
		}
		if _, err := fs.Stat(fsys, name); err == nil {
			if strings.HasPrefix(p, "/_app/") || strings.HasPrefix(p, "/assets/") {
				c.Header("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				c.Header("Cache-Control", "no-cache")
			}
			if strings.HasSuffix(p, ".webmanifest") {
				c.Header("Content-Type", "application/manifest+json")
			}
			c.Request.URL.Path = "/" + name
			fileServer.ServeHTTP(c.Writer, c.Request)
			return
		}
		// SPA 路由回退 index.html
		c.Header("Cache-Control", "no-cache")
		c.Data(http.StatusOK, "text/html; charset=utf-8", index)
	})
}

// authMiddleware 校验访问令牌：仅覆盖 /api/* 与 /mcp（/healthz、/uploads 与前端静态资源放行）。
// 支持 Authorization: Bearer <token>、?token=<token> 与 cookie qingye_token，
// 便于无头客户端走 Header，浏览器直连走 cookie/查询参数。
func authMiddleware(token string) gin.HandlerFunc {
	return func(c *gin.Context) {
		p := c.Request.URL.Path
		if !strings.HasPrefix(p, "/api/") && p != "/api" && p != "/mcp" {
			c.Next()
			return
		}
		if tokenMatches(c.Request, token) {
			c.Next()
			return
		}
		c.Header("WWW-Authenticate", `Bearer realm="qingye"`)
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
			"code": http.StatusUnauthorized, "message": "未授权：缺少或无效的访问令牌", "data": nil,
		})
	}
}

// tokenMatches 从 Header / 查询参数 / Cookie 提取令牌并做常量时间比较。
func tokenMatches(r *http.Request, token string) bool {
	got := ""
	if h := strings.TrimSpace(r.Header.Get("Authorization")); h != "" {
		if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
			got = strings.TrimSpace(h[7:])
		} else {
			got = h
		}
	}
	if got == "" {
		got = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	if got == "" {
		if ck, err := r.Cookie("qingye_token"); err == nil {
			got = strings.TrimSpace(ck.Value)
		}
	}
	if got == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1
}

// corsMiddleware 限定允许的开发期前端源；origin 不在白名单时仍放行但不带 CORS 头
func corsMiddleware(origins []string) gin.HandlerFunc {
	allow := make(map[string]bool, len(origins))
	allowAll := false
	for _, o := range origins {
		if o == "*" {
			allowAll = true
		}
		allow[o] = true
	}
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		if origin != "" {
			if allowAll {
				c.Header("Access-Control-Allow-Origin", "*")
			} else if allow[origin] {
				c.Header("Access-Control-Allow-Origin", origin)
				c.Header("Vary", "Origin")
			}
			c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization")
			c.Header("Access-Control-Max-Age", "86400")
		}
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
