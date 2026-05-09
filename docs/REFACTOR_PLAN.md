# Kiro-Go 后续重构计划

## 当前基线

项目已经采用 `cmd + internal` 分层：

- `cmd/kiro-server/main.go`：启动入口
- `internal/api`：HTTP API、认证、路由
- `internal/admin`：Admin API 与 Web UI
- `internal/service/credential`：凭据池、Token 刷新、统计、保活、失效清理
- `internal/service/provider`：上游调用、重试、MCP、用量查询
- `internal/service/translator`：协议转换
- `internal/service/streaming`：流式事件处理
- `internal/model`：共享模型
- `internal/platform`：基础设施工具

## 已完成事项

- 入口从业务逻辑中拆离。
- 核心服务拆入 `internal/service/*`。
- Admin 与 API 层拆分。
- 测试按包迁移，当前可使用 `go test ./...` 验证。
- 凭据失效清理已后台化：每 3 小时清理 `too_many_failures` / `invalid_grant`。

## 后续可选拆分

### 1. `internal/service/credential`

当前职责仍较多：

- 凭据加载与目录规整
- Token 刷新与 per-credential 锁
- 后台保活
- 统计持久化
- Admin 操作
- 失效凭据清理

建议保持包名不变，继续按文件拆分职责，例如：

- `loader.go`
- `persistence.go`
- `cleanup.go`
- `keepalive.go`

### 2. `internal/service/translator`

协议转换逻辑较集中，后续可以拆为：

- `messages.go`
- `tools.go`
- `thinking.go`
- `history.go`

### 3. `internal/service/streaming`

流式处理已经按 handler、processor、eventstream、sse 拆分。后续重点是增加事件顺序测试，而不是继续抽象。

### 4. `internal/admin`

Admin API 文件较大，可以按路由拆分：

- `credentials.go`
- `bulk.go`
- `import.go`
- `config.go`

## 重构原则

- 不把业务逻辑放回 `cmd/kiro-server`。
- 优先保留当前包边界，先拆文件，再考虑拆包。
- 凭据状态变更必须同步考虑内存状态、磁盘持久化、Admin 展示和自动清理。
- 每个阶段保持 `go test ./...` 通过。

## 验证命令

```bash
go test ./...
go build -trimpath -ldflags="-s -w" -o /tmp/kiro-server-check ./cmd/kiro-server
```
