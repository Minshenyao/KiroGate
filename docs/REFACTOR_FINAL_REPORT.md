# Kiro-Go 重构状态报告

## 当前结论

项目当前已经完成从单一 `package main` 到 `cmd + internal` 的结构迁移。`cmd/kiro-server/main.go` 只承担启动职责，核心业务代码位于 `internal/`。

## 当前分层

```
cmd/kiro-server/main.go
internal/api/          # HTTP API、认证、路由
internal/admin/        # Admin API 与 Web UI
internal/config/       # 配置加载
internal/model/        # 共享模型与模型映射
internal/platform/     # 日志、HTTP client、响应、ID 生成
internal/service/      # 凭据、上游、转换、流式、token、websearch
```

## 已解决的问题

- 入口文件不再承载业务逻辑。
- API、Admin、Provider、Credential、Streaming、Translator 等职责已经拆分到独立包。
- 循环依赖通过 `model`、`platform`、`service` 分层和少量类型别名隔离。
- 测试已经迁移到对应包，当前可通过 `go test ./...`。

## 当前新增维护机制

- `TokenManager` 会每 3 小时自动清理明确失效凭据。
- 清理条件与 Admin 手动清理一致：`disabled=true` 且 `disabledReason` 为 `too_many_failures` 或 `invalid_grant`。
- 目录模式下会删除对应 `<id>-<slug>.json` 文件；单文件模式下会重写凭据文件。

## 仍需注意

- `credential`、`translator`、`streaming`、`admin` 包内仍有较大文件，后续可以继续按职责拆小文件。
- `disabledReason` 已写入凭据 JSON，用于服务重启后继续识别明确失效凭据；相关改动需要保持内存状态和文件状态一致。
- 新增 endpoint 时应通过 `internal/service/endpoint.KiroEndpoint` 扩展，不要在 Provider 中硬编码分支。

## 建议

- 保持当前 `internal/` 分层，不再回退到 `cmd` 单包结构。
- 功能变更优先补充对应包的单元测试。
- 文档以当前代码结构为准，历史的单包结构描述不再适用。
