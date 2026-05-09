# Kiro-Go 项目结构说明

## 当前结构

当前项目已经迁移到标准 Go 分层结构，`cmd/kiro-server` 只保留启动入口，业务代码位于 `internal/`。

```
kiro-go/
├── cmd/
│   └── kiro-server/
│       └── main.go                  # 参数解析、配置加载、依赖初始化、启动 HTTP 服务
├── internal/
│   ├── api/
│   │   ├── handler/                 # /v1 与 /cc/v1 HTTP handler
│   │   ├── middleware/              # API Key 认证
│   │   └── router/                  # 路由注册
│   ├── admin/                       # Admin API 与内嵌 Web UI
│   ├── config/                      # config.json 加载、默认值、有效区域解析
│   ├── model/                       # Anthropic / Kiro 请求响应模型
│   ├── platform/                    # HTTP client、日志、响应、ID 生成等底层工具
│   └── service/
│       ├── credential/              # 凭据池、Token 刷新、统计、自动清理
│       ├── endpoint/                # Kiro endpoint 抽象
│       ├── provider/                # 上游调用、重试、MCP、用量查询
│       ├── streaming/               # AWS event-stream 解码与 SSE 转换
│       ├── tokens/                  # 本地/远程 token 计数
│       ├── translator/              # Anthropic Messages -> Kiro 请求转换
│       └── websearch/               # MCP web_search 适配
├── docs/
├── go.mod
└── README.md
```

## 关键模块

| 模块 | 职责 |
|------|------|
| `cmd/kiro-server` | 进程入口、配置/凭据加载、服务启动 |
| `internal/api` | 对外 HTTP API、认证中间件、路由 |
| `internal/admin` | 凭据管理、批量操作、余额查询、Admin UI |
| `internal/service/credential` | 多凭据池、刷新锁、后台保活、统计持久化、失效清理 |
| `internal/service/provider` | 上游 Kiro API 调用、错误分类、重试与 MCP |
| `internal/service/translator` | 协议转换和工具名映射 |
| `internal/service/streaming` | event-stream 解析、thinking/text/tool SSE 输出 |
| `internal/model` | 共享数据结构与模型映射 |

## 凭据文件维护

- 单文件模式：使用 `--credentials credentials.json`，运行时会按原格式回写。
- 目录模式：配置 `credentialsDir` 后，每个凭据写入一个 `<id>-<slug>.json` 文件，统计写入 `_stats.json`。
- 后台每 3 小时自动清理明确失效凭据：`disabled=true` 且 `disabledReason` 为 `too_many_failures` 或 `invalid_grant`。
- 自动清理复用 Admin 的 `PurgeInvalid()`，会保留 suspended、quotaExhausted、rateLimited 和手动禁用凭据。

## 当前状态

- 代码可以通过 `go test ./...`。
- 入口已经精简到 `cmd/kiro-server/main.go`。
- 大部分业务逻辑已经按功能域拆入 `internal/`。
- 仍有部分包体量较大，例如 `credential`、`translator`、`streaming` 和 `admin`，后续可以在保持包边界不变的前提下继续拆文件。

## 后续建议

- 新功能优先放入现有职责边界内，不再向 `cmd/kiro-server` 增加业务逻辑。
- 凭据状态相关改动需要同时考虑内存状态、磁盘写回和 Admin 展示。
- 涉及上游协议或流式输出时，应补充对应包的单元测试。
