package config

import (
	pkglogger "easy-strm/internal/pkg/logger"
	"os"

	"easy-strm/internal/domain"

	"gopkg.in/yaml.v2"
)

type Config struct {
	EmbyProxy   domain.EmbyProxyConfig `yaml:"emby_proxy"`
	AppID       string                 `yaml:"app_id"`
	AppSecret   string                 `yaml:"app_secret"`
	RedirectURI string                 `yaml:"redirect_uri"`
	BaseURL     string                 `yaml:"base_url"`
	ServerURL   string                 `yaml:"server_url"` // 本服务的访问地址，用于生成STRM文件中的直链URL
	JWTSecret   string                 `yaml:"jwt_secret"`
	// DirectLinkServerUA: Emby 服务端（UA 以 Emby/ 开头）来取直链时改用的 UA。
	// 115 的直链与申请时的 UA 精确绑定，而 Emby 取到 302 后实际下载的是 ffmpeg
	// （UA 形如 Lavf/59.27.100），UA 不一致会 403。留空则保持原行为（用请求方 UA）。
	DirectLinkServerUA string `yaml:"direct_link_server_ua"`
	PostgreSQL         struct {
		Host     string `yaml:"host"`
		Port     int    `yaml:"port"`
		Database string `yaml:"database"`
		User     string `yaml:"user"`
		Password string `yaml:"password"`
	} `yaml:"postgresql"`
	Redis RedisConfig `yaml:"redis"`
	Log   struct {
		OutputType string `yaml:"output_type"` // console or file
		LogLevel   string `yaml:"log_level"`   // 日志级别：DEBUG, INFO, WARN, ERROR
		LogDir     string `yaml:"log_dir"`     // 日志目录
		KeepDays   int    `yaml:"keep_days"`   // 日志保留天数
	} `yaml:"log"`
}

// RedisConfig Redis 连接参数。DB 为库号（默认 0），PoolSize 为连接池上限（0 表示用 go-redis 默认值）。
type RedisConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
	PoolSize int    `yaml:"pool_size"`
}

var globalConfig *Config

// Load 读取 config.yaml 与环境变量（环境变量优先），并记为进程配置。
func Load() *Config {
	// 默认配置
	config := &Config{
		EmbyProxy: domain.DefaultEmbyProxyConfig(),
		BaseURL:   "https://proapi.115.com",
		ServerURL: "http://localhost:8082", // 默认本服务地址
		JWTSecret: "default_jwt_secret",
		PostgreSQL: struct {
			Host     string `yaml:"host"`
			Port     int    `yaml:"port"`
			Database string `yaml:"database"`
			User     string `yaml:"user"`
			Password string `yaml:"password"`
		}{},
		Log: struct {
			OutputType string `yaml:"output_type"`
			LogLevel   string `yaml:"log_level"`
			LogDir     string `yaml:"log_dir"`
			KeepDays   int    `yaml:"keep_days"`
		}{OutputType: "console", LogLevel: "INFO", LogDir: "logs", KeepDays: 7},
	}

	// 从config.yaml读取配置
	if _, err := os.Stat("config.yaml"); err == nil {
		data, err := os.ReadFile("config.yaml")
		if err == nil {
			err := yaml.Unmarshal(data, config)
			if err != nil {
				pkglogger.Error("配置解析失败，原始配置内容已省略")
				panic("配置解析失败")
			}
		}
	}

	// 环境变量优先级高于配置文件
	if appID := os.Getenv("APP_ID"); appID != "" {
		config.AppID = appID
	}
	if appSecret := os.Getenv("APP_SECRET"); appSecret != "" {
		config.AppSecret = appSecret
	}
	if redirectURI := os.Getenv("REDIRECT_URI"); redirectURI != "" {
		config.RedirectURI = redirectURI
	}
	if baseURL := os.Getenv("BASE_URL"); baseURL != "" {
		config.BaseURL = baseURL
	}
	if serverURL := os.Getenv("SERVER_URL"); serverURL != "" {
		config.ServerURL = serverURL
	}
	if jwtSecret := os.Getenv("JWT_SECRET"); jwtSecret != "" {
		config.JWTSecret = jwtSecret
	}
	if serverUA := os.Getenv("DIRECT_LINK_SERVER_UA"); serverUA != "" {
		config.DirectLinkServerUA = serverUA
	}
	if pgHost := os.Getenv("PG_HOST"); pgHost != "" {
		config.PostgreSQL.Host = pgHost
	}
	if pgPort := os.Getenv("PG_PORT"); pgPort != "" {
		config.PostgreSQL.Port = parseInt(pgPort)
	}
	if pgDatabase := os.Getenv("PG_DATABASE"); pgDatabase != "" {
		config.PostgreSQL.Database = pgDatabase
	}
	if pgUser := os.Getenv("PG_USER"); pgUser != "" {
		config.PostgreSQL.User = pgUser
	}
	if pgPassword := os.Getenv("PG_PASSWORD"); pgPassword != "" {
		config.PostgreSQL.Password = pgPassword
	}
	if redisHost := os.Getenv("REDIS_HOST"); redisHost != "" {
		config.Redis.Host = redisHost
	}
	if redisPort := os.Getenv("REDIS_PORT"); redisPort != "" {
		config.Redis.Port = parseInt(redisPort)
	}
	if redisPassword := os.Getenv("REDIS_PASSWORD"); redisPassword != "" {
		config.Redis.Password = redisPassword
	}
	if redisDB := os.Getenv("REDIS_DB"); redisDB != "" {
		config.Redis.DB = parseInt(redisDB)
	}
	if redisPoolSize := os.Getenv("REDIS_POOL_SIZE"); redisPoolSize != "" {
		config.Redis.PoolSize = parseInt(redisPoolSize)
	}
	if logOutputType := os.Getenv("LOG_OUTPUT_TYPE"); logOutputType != "" {
		config.Log.OutputType = logOutputType
	}
	if logLevel := os.Getenv("LOG_LEVEL"); logLevel != "" {
		config.Log.LogLevel = logLevel
	}

	var err error
	config.EmbyProxy, err = config.EmbyProxy.Normalize()
	if err != nil {
		panic(err.Error())
	}
	globalConfig = config
	return config
}

// Get 返回进程配置；未加载时先 Load。
func Get() *Config {
	if globalConfig == nil {
		return Load()
	}
	return globalConfig
}

func parseInt(s string) int {
	result := 0
	for _, c := range s {
		if c >= '0' && c <= '9' {
			result = result*10 + int(c-'0')
		}
	}
	return result
}
