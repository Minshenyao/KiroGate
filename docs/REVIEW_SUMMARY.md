# Kiro-Go 项目审查总结

## 审查结论

当前项目结构已经迁移到 `cmd + internal`，整体职责边界清晰，代码可以正常编译和测试。后续维护应继续沿用现有分层。

## 当前结构

| 路径 | 功能 |
|------|------|
| `cmd/kiro-server` | 进程入口、配置加载、服务启动 |
| `internal/api` | 对外 HTTP API 与认证中间件 |
| `internal/admin` | Admin API、批量操作、凭据导入、Web UI |
| `internal/service/credential` | 凭据池、Token 刷新、统计持久化、后台保活、失效清理 |
| `internal/service/provider` | Kiro 上游调用、重试、MCP、用量查询 |
| `internal/service/translator` | Anthropic Messages 到 Kiro 请求转换 |
| `internal/service/streaming` | AWS event-stream 解码与 SSE 输出 |
| `internal/model` | 数据模型、模型别名和工具内容解析 |

## 近期维护点

- 后台每 3 小时自动清理明确失效凭据文件。
- `disabledReason` 已持久化到凭据 JSON，避免服务重启后丢失失效判定依据。
- `/healthz` 是当前健康检查接口。
- Admin 手动清理和后台自动清理复用同一个 `PurgeInvalid()` 判定逻辑。

## 测试状态

当前建议使用：

```bash
go test ./...
```

## 风险和注意事项

- 凭据文件是状态文件，涉及删除、禁用、刷新和导入的改动需要关注磁盘写回。
- 目录模式只应删除受控的 `<id>-<slug>.json` 文件，`_stats.json` 和非标准文件不应被误删。
- 流式处理涉及 SSE 事件顺序，变更时需要保留 thinking、text、tool_use 三类块的兼容性。

## 后续建议

- 继续增加 `credential`、`translator`、`streaming` 的单元测试覆盖。
- 如果新增配置项，同步更新 `README.md`、`docs/CONFIG_USAGE.md` 和示例配置。
- 如果新增路由，同步更新 `README.md` 和 Admin 前端调用说明。
