package config

import (
	"os"
	"strconv"
)

type Config struct {
	Port                 string
	UpstreamURL          string
	APIKey               string
	Model                string
	ChatModel            string
	ChatFallbackModel    string
	SiteName             string
	DataDir              string
	DBFile               string
	GoogleClientID       string
	GoogleClientSecret   string
	BaseURL              string
	GoogleRedirectURI    string
	LimitGuestSession    int
	LimitGuestWeek       int
	LimitUserSession     int
	LimitUserWeek        int
}

func firstNonEmpty(v ...string) string { for _,x:=range v { if x!="" { return x } }; return "" }
func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func Load() Config {
	base := env("BASE_URL", "https://zynx.blueflutex.in")
	// trim trailing slash
	for len(base) > 0 && base[len(base)-1] == '/' { base = base[:len(base)-1] }
	model := env("MODEL", "auto")
	chatModel := env("ZYNX_CHAT_MODEL", "")
	if chatModel == "" {
		if model == "auto" { chatModel = "nvidia/nemotron-3.5-lightning:free" } else { chatModel = model }
	}
	fallback := env("ZYNX_CHAT_FALLBACK_MODEL", "")
	if fallback == "" {
		if model == "auto" { fallback = "google/gemma-4-26b-a4b-it:free" }
	}
	dataDir := env("DATA_DIR", "")
	return Config{
		Port:              env("PORT", "3080"),
		UpstreamURL:       env("UPSTREAM_URL", "https://openrouter.ai/api/v1/chat/completions"),
		APIKey:            firstNonEmpty(os.Getenv("OPENROUTER_API_KEY"), os.Getenv("FREELLMAPI_KEY")),
		Model:             model,
		ChatModel:         chatModel,
		ChatFallbackModel: fallback,
		SiteName:          env("SITE_NAME", "Zynx"),
		DataDir:           dataDir,
		DBFile:            "", // filled by main
		GoogleClientID:    env("GOOGLE_CLIENT_ID", ""),
		GoogleClientSecret:env("GOOGLE_CLIENT_SECRET", ""),
		BaseURL:           base,
		GoogleRedirectURI: env("GOOGLE_REDIRECT_URI", base+"/api/auth/google/callback"),
		LimitGuestSession: envInt("LIMIT_GUEST_SESSION", 15),
		LimitGuestWeek:    envInt("LIMIT_GUEST_WEEK", 40),
		LimitUserSession:  envInt("LIMIT_USER_SESSION", 40),
		LimitUserWeek:     envInt("LIMIT_USER_WEEK", 150),
	}
}
