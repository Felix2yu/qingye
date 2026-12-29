package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// Config 应用配置
type Config struct {
	Port              string   // HTTP 监听端口
	DBPath            string   // SQLite 数据库文件路径
	UploadDir         string   // 照片上传目录
	CORSOrigins       []string // 允许跨域的来源
	MaxUploadMB       int64    // 单张照片大小上限（MB）
	PlantbookClientID string   // Plantbook OAuth2 client_id（在线植物资料，与 secret 同时配置才启用）
	PlantbookSecret   string   // Plantbook OAuth2 client_secret
	PlantbookToken    string   // 可选：直接使用的 access_token（对应官方 PLANTBOOK_ACCESS_TOKEN，调试用）
	WebDir            string   // 可选：覆盖前端来源的磁盘目录；默认用 go:embed 内嵌产物
	Token             string   // 访问令牌（QINGYE_TOKEN）；为空则不启用鉴权（向后兼容）
	MCPWrite          bool     // 是否向 MCP 暴露写工具（QINGYE_MCP_WRITE=1/true 才开启）
}

// Load 从环境变量加载配置（支持 .env 文件）
func Load() *Config {
	_ = godotenv.Load()

	return &Config{
		Port:              getEnv("PORT", "8081"),
		DBPath:            getEnv("DB_PATH", "./data/qingye.db"),
		UploadDir:         getEnv("UPLOAD_DIR", "./uploads"),
		CORSOrigins:       splitCSV(getEnv("CORS_ORIGINS", "http://localhost:5173")),
		MaxUploadMB:       int64(parseInt(getEnv("MAX_UPLOAD_MB", "10"), 10)),
		PlantbookClientID: getEnv("PLANTBOOK_CLIENT_ID", ""),
		PlantbookSecret:   getEnv("PLANTBOOK_CLIENT_SECRET", ""),
		PlantbookToken:    getEnv("PLANTBOOK_ACCESS_TOKEN", ""),
		WebDir:            getEnv("WEB_DIR", ""),
		Token:             strings.TrimSpace(getEnv("TOKEN", "")),
		MCPWrite:          envBool(getEnv("MCP_WRITE", "")),
	}
}

// envBool 识别常见的开启写法；其余一律视为关闭。
func envBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// getEnv 读取配置项：优先 QINGYE_<KEY>，兼容无前缀旧名称 <KEY>。
func getEnv(key, fallback string) string {
	if v := os.Getenv("QINGYE_" + key); v != "" {
		return v
	}
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func parseInt(s string, fallback int64) int64 {
	var n int64
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
		return fallback
	}
	return n
}
