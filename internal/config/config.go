package config

import (
	"encoding/json"
	"math/rand"
	"os"
	"strings"
)

var systemVersionPool = []string{"darwin#24.6.0", "win32#10.0.22631"}

func defaultSystemVersion() string {
	return systemVersionPool[rand.Intn(len(systemVersionPool))]
}

type Config struct {
	Host                             string `json:"host"`
	Port                             int    `json:"port"`
	Region                           string `json:"region"`
	AuthRegion                       string `json:"authRegion,omitempty"`
	APIRegion                        string `json:"apiRegion,omitempty"`
	KiroVersion                      string `json:"kiroVersion,omitempty"`
	MachineID                        string `json:"machineId,omitempty"`
	APIKey                           string `json:"apiKey"`
	SystemVersion                    string `json:"systemVersion,omitempty"`
	NodeVersion                      string `json:"nodeVersion,omitempty"`
	TLSBackend                       string `json:"tlsBackend,omitempty"`
	ProxyURL                         string `json:"proxyUrl,omitempty"`
	ProxyUsername                    string `json:"proxyUsername,omitempty"`
	ProxyPassword                    string `json:"proxyPassword,omitempty"`
	CountTokensAPIURL                string `json:"countTokensApiUrl,omitempty"`
	CountTokensAPIKey                string `json:"countTokensApiKey,omitempty"`
	CountTokensAuthType              string `json:"countTokensAuthType,omitempty"`
	LoadBalancingMode                string `json:"loadBalancingMode,omitempty"`
	ExtractThinking                  bool   `json:"extractThinking"`
	DefaultEndpoint                  string `json:"defaultEndpoint,omitempty"`
	AdminAPIKey                      string `json:"adminApiKey,omitempty"`
	RefreshAllOnStartup              bool   `json:"refreshAllOnStartup,omitempty"`
	ForceRefreshBeforeRequest        bool   `json:"forceRefreshBeforeRequest,omitempty"`
	CredentialsDir                   string `json:"credentialsDir,omitempty"`
	SuspendedRecoveryIntervalSeconds int    `json:"suspendedRecoveryIntervalSeconds,omitempty"`
	SuspendedRecoveryTimeoutSeconds  int    `json:"suspendedRecoveryTimeoutSeconds,omitempty"`
	SuspendedRecoveryWorkers         int    `json:"suspendedRecoveryWorkers,omitempty"`
	AccountThrottleFailover          bool   `json:"accountThrottleFailover"`
	AccountThrottleCooldownSeconds   int    `json:"accountThrottleCooldownSeconds,omitempty"`
	PromptCacheEnabled               bool   `json:"promptCacheEnabled"`
}

func DefaultConfig() Config {
	return Config{
		Host:                             "127.0.0.1",
		Port:                             8990,
		Region:                           "us-east-1",
		AuthRegion:                       "us-east-1",
		APIRegion:                        "us-east-1",
		KiroVersion:                      "0.11.107",
		SystemVersion:                    defaultSystemVersion(),
		NodeVersion:                      "22.22.0",
		TLSBackend:                       "rustls",
		ProxyURL:                         "",
		ProxyUsername:                    "",
		ProxyPassword:                    "",
		CountTokensAuthType:              "x-api-key",
		LoadBalancingMode:                "priority",
		ExtractThinking:                  true,
		DefaultEndpoint:                  "ide",
		SuspendedRecoveryIntervalSeconds: 300,
		SuspendedRecoveryTimeoutSeconds:  70,
		SuspendedRecoveryWorkers:         8,
		AccountThrottleFailover:          true,
		AccountThrottleCooldownSeconds:   1800,
		PromptCacheEnabled:               true,
	}
}

func LoadConfig(path string) (Config, error) {
	cfg := DefaultConfig()

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if strings.TrimSpace(string(data)) == "" {
		return cfg, nil
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}

	if strings.TrimSpace(cfg.Host) == "" {
		cfg.Host = "127.0.0.1"
	}
	if cfg.Port == 0 {
		cfg.Port = 8990
	}
	if strings.TrimSpace(cfg.Region) == "" {
		cfg.Region = "us-east-1"
	}
	if strings.TrimSpace(cfg.KiroVersion) == "" {
		cfg.KiroVersion = "0.11.107"
	}
	if strings.TrimSpace(cfg.SystemVersion) == "" {
		cfg.SystemVersion = defaultSystemVersion()
	}
	if strings.TrimSpace(cfg.NodeVersion) == "" {
		cfg.NodeVersion = "22.22.0"
	}
	if strings.TrimSpace(cfg.TLSBackend) == "" {
		cfg.TLSBackend = "rustls"
	}
	if strings.TrimSpace(cfg.CountTokensAuthType) == "" {
		cfg.CountTokensAuthType = "x-api-key"
	}
	if strings.TrimSpace(cfg.LoadBalancingMode) == "" {
		cfg.LoadBalancingMode = "priority"
	}
	if strings.TrimSpace(cfg.DefaultEndpoint) == "" {
		cfg.DefaultEndpoint = "ide"
	}
	if strings.TrimSpace(cfg.AuthRegion) == "" {
		cfg.AuthRegion = cfg.Region
	}
	if strings.TrimSpace(cfg.APIRegion) == "" {
		cfg.APIRegion = cfg.Region
	}
	if cfg.SuspendedRecoveryIntervalSeconds <= 0 {
		cfg.SuspendedRecoveryIntervalSeconds = 300
	}
	if cfg.SuspendedRecoveryIntervalSeconds < 60 {
		cfg.SuspendedRecoveryIntervalSeconds = 60
	}
	if cfg.SuspendedRecoveryTimeoutSeconds <= 0 {
		cfg.SuspendedRecoveryTimeoutSeconds = 70
	}
	if cfg.SuspendedRecoveryTimeoutSeconds < 5 {
		cfg.SuspendedRecoveryTimeoutSeconds = 5
	}
	if cfg.SuspendedRecoveryTimeoutSeconds > 300 {
		cfg.SuspendedRecoveryTimeoutSeconds = 300
	}
	if cfg.SuspendedRecoveryWorkers <= 0 {
		cfg.SuspendedRecoveryWorkers = 8
	}
	if cfg.SuspendedRecoveryWorkers > 64 {
		cfg.SuspendedRecoveryWorkers = 64
	}
	if cfg.AccountThrottleCooldownSeconds <= 0 {
		cfg.AccountThrottleCooldownSeconds = 1800
	}

	return cfg, nil
}

func (c Config) EffectiveAuthRegion() string {
	if strings.TrimSpace(c.AuthRegion) != "" {
		return c.AuthRegion
	}
	return c.Region
}

func (c Config) EffectiveAPIRegion() string {
	if strings.TrimSpace(c.APIRegion) != "" {
		return c.APIRegion
	}
	return c.Region
}
