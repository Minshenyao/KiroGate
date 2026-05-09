package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/anthropics/kiro-api-go/internal/api/router"
	"github.com/anthropics/kiro-api-go/internal/config"
	"github.com/anthropics/kiro-api-go/internal/platform/logging"
	"github.com/anthropics/kiro-api-go/internal/service/credential"
	"github.com/anthropics/kiro-api-go/internal/service/provider"
	"github.com/anthropics/kiro-api-go/internal/service/tokens"
)

var logger = logging.Logger

func main() {
	var configPath string
	var credentialsPath string

	flag.StringVar(&configPath, "c", "config.json", "配置文件路径")
	flag.StringVar(&configPath, "config", "config.json", "配置文件路径")
	flag.StringVar(&credentialsPath, "credentials", "credentials.json", "凭据文件路径")
	flag.Parse()

	cfg, err := config.LoadConfig(configPath)
	if err != nil {
		logger.Fatal("加载配置失败", "err", err)
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		logger.Fatal("配置文件中未设置 apiKey")
	}

	var (
		creds            []credential.Credential
		isMultipleFormat bool
		credSource       string
	)
	if dir := strings.TrimSpace(cfg.CredentialsDir); dir != "" {
		credSource = dir
		creds, err = credential.LoadCredentialsDir(dir)
		if err != nil {
			logger.Fatal("加载凭据目录失败", "dir", dir, "err", err)
		}
		logger.Info("从目录加载凭据", "dir", dir, "count", len(creds))
		// 目录模式下保留文件参数为空：所有写操作都走目录
		credentialsPath = ""
		isMultipleFormat = true
	} else {
		credSource = credentialsPath
		creds, isMultipleFormat, err = credential.LoadCredentials(credentialsPath)
		if err != nil {
			logger.Fatal("加载凭据失败", "err", err)
		}
	}
	_ = credSource

	if envAPIKey := strings.TrimSpace(os.Getenv("KIRO_API_KEY")); envAPIKey != "" {
		creds = append([]credential.Credential{
			{
				AuthMethod: "api_key",
				KiroAPIKey: envAPIKey,
				Priority:   -1,
			},
		}, creds...)
	}

	tokenManager := credential.NewTokenManager(cfg, creds, credentialsPath, isMultipleFormat)
	if cfg.RefreshAllOnStartup {
		logger.Info("启动前预刷新全部凭据")
		tokenManager.RefreshAll(context.Background())
	}
	upstreamProvider := provider.NewProvider(cfg, tokenManager)

	tokens.InstallRemoteCountTokens(cfg)

	mux := router.Build(cfg, tokenManager, upstreamProvider)

	addr := net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port))
	server := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 15 * time.Second,
	}

	printBanner(cfg, addr, len(creds))

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sigCh
		logger.Info("收到退出信号，保存统计数据...")
		tokenManager.FlushStats()
		os.Exit(0)
	}()

	logger.Fatal("服务退出", "err", server.ListenAndServe())
}

// printBanner 打印启动横幅，突出展示监听地址、Admin UI 与主要端点。
// 使用 ANSI 颜色；终端不支持时仍可读（颜色码不影响布局）。
func printBanner(cfg config.Config, addr string, credCount int) {
	const (
		reset   = "\x1b[0m"
		bold    = "\x1b[1m"
		dim     = "\x1b[2m"
		cyan    = "\x1b[36m"
		magenta = "\x1b[35m"
		green   = "\x1b[32m"
		yellow  = "\x1b[33m"
	)
	baseURL := "http://" + addr
	adminURL := baseURL + "/admin"
	lbMode := cfg.LoadBalancingMode
	if lbMode == "" {
		lbMode = "priority"
	}

	lines := []string{
		"",
		magenta + "  ┌──────────────────────────────────────────────────────────────┐" + reset,
		magenta + "  │" + bold + cyan + "             ██╗  ██╗██╗██████╗  ██████╗                      " + reset + magenta + "│" + reset,
		magenta + "  │" + bold + cyan + "             ██║ ██╔╝██║██╔══██╗██╔═══██╗                     " + reset + magenta + "│" + reset,
		magenta + "  │" + bold + cyan + "             █████╔╝ ██║██████╔╝██║   ██║                     " + reset + magenta + "│" + reset,
		magenta + "  │" + bold + cyan + "             ██╔═██╗ ██║██╔══██╗██║   ██║                     " + reset + magenta + "│" + reset,
		magenta + "  │" + bold + cyan + "             ██║  ██╗██║██║  ██║╚██████╔╝                     " + reset + magenta + "│" + reset,
		magenta + "  │" + bold + cyan + "             ╚═╝  ╚═╝╚═╝╚═╝  ╚═╝ ╚═════╝                      " + reset + magenta + "│" + reset,
		magenta + "  │" + dim + "               Kiro API Proxy · Go · Minshenyao               " + reset + magenta + "│" + reset,
		magenta + "  ├──────────────────────────────────────────────────────────────┤" + reset,
		fmt.Sprintf(magenta+"  │  "+reset+bold+"API Base "+reset+"   "+green+"%-48s"+reset+magenta+"│"+reset, baseURL),
	}
	if strings.TrimSpace(cfg.AdminAPIKey) != "" {
		lines = append(lines,
			fmt.Sprintf(magenta+"  │  "+reset+bold+"Admin UI "+reset+"   "+yellow+"%-48s"+reset+magenta+"│"+reset, adminURL),
		)
	} else {
		lines = append(lines,
			magenta+"  │  "+reset+bold+"Admin UI "+reset+"   "+dim+"未启用（config.adminApiKey 为空）             "+reset+magenta+"│"+reset,
		)
	}
	lines = append(lines,
		magenta+"  ├──────────────────────────────────────────────────────────────┤"+reset,
		fmt.Sprintf(magenta+"  │  "+reset+"POST "+cyan+"%-55s"+reset+magenta+"│"+reset, "/v1/messages"),
		fmt.Sprintf(magenta+"  │  "+reset+"POST "+cyan+"%-55s"+reset+magenta+"│"+reset, "/v1/messages/count_tokens"),
		fmt.Sprintf(magenta+"  │  "+reset+"POST "+cyan+"%-55s"+reset+magenta+"│"+reset, "/cc/v1/messages"),
		fmt.Sprintf(magenta+"  │  "+reset+"GET  "+cyan+"%-55s"+reset+magenta+"│"+reset, "/v1/models"),
		magenta+"  ├──────────────────────────────────────────────────────────────┤"+reset,
		fmt.Sprintf(magenta+"  │  "+reset+dim+"凭据: "+reset+"%-3d  "+dim+"负载: "+reset+"%-10s  "+dim+"Endpoint: "+reset+"%-12s         "+magenta+"│"+reset,
			credCount, lbMode, defaultStr(cfg.DefaultEndpoint, "ide")),
		magenta+"  └──────────────────────────────────────────────────────────────┘"+reset,
		"",
	)
	for _, line := range lines {
		fmt.Fprintln(os.Stderr, line)
	}
}

func defaultStr(s, fallback string) string {
	if strings.TrimSpace(s) == "" {
		return fallback
	}
	return s
}
