# 架构设计

## 核心模块

### 1. 凭据管理（internal/service/credential）
- `TokenManager`: 多凭据池管理
- 自动 Token 刷新（OAuth social/idc + API Key）
- 失败计数 + 自动禁用 + 自愈机制
- 统计数据持久化（success_count, last_used_at）
- 每 3 小时自动清理明确失效凭据文件（`too_many_failures` / `invalid_grant`）
- Suspended 恢复调度状态（最近检测时间、下次检测时间、退避间隔）

### 2. 负载均衡
- **Priority 模式**: 按优先级顺序选择
- **Balanced 模式**: Least-Used 策略（success_count 最少优先）

### 3. 端点抽象（internal/service/endpoint）
- `KiroEndpoint` 接口：URL 构建 + 请求装饰 + 错误识别
- `IdeEndpoint` 实现：AWS Q IDE 端点
- 可扩展支持 CLI 等其他端点

### 4. 上游调用（internal/service/provider）
- 智能重试：429/503 指数退避
- 状态管理：Suspended/QuotaExhausted/RateLimit
- Bearer token 失效自动强制刷新
- Suspended 恢复检测：后台只检查到期凭据；仍挂起或探测失败时按 5m/10m/20m/.../1h 退避；Admin 可手动强制检测

### 5. 流式处理（internal/service/streaming）
- AWS event-stream 协议解码
- Thinking 块提取（可选）
- SSE 格式转换

### 6. Admin 模块（internal/admin）
- RESTful API：凭据 CRUD + 余额查询 + 配置管理 + 手动挂起恢复
- Web UI：单页应用 + 深色/亮色主题
- 实时监控：成功率、失败计数、挂起检测摘要
- 余额策略：翻页不自动查额度，仅缓存展示；手动或批量按钮触发上游查询

## 数据流

```
Client Request
    ↓
API Key 认证
    ↓
TokenManager.Candidates() → 选择凭据
    ↓
TokenManager.Acquire() → 获取/刷新 Token
    ↓
Provider.Call() → 调用上游
    ↓
重试逻辑（429/503）
    ↓
流式解码 / JSON 响应
    ↓
TokenManager.MarkSuccess() → 更新统计
    ↓
返回客户端
```

## 错误处理

- **Permanent 错误**: invalid_grant → 立即禁用凭据
- **Transient 错误**: 429/503 → 重试 + 指数退避
- **Token 失效**: bearer token invalid → 强制刷新
- **配额耗尽**: MONTHLY_REQUEST_COUNT → 标记 + 切换
- **刷新失败**: 累积 3 次 → 自动禁用 → 全灭自愈
- **失效清理**: disabled 且原因为 too_many_failures / invalid_grant → 后台每 3 小时清理
- **挂起恢复**: suspended → 后台按退避策略定时检测；恢复后回归可用；月度额度耗尽则转为 quotaExhausted

## 并发安全

- `TokenManager.mu`: 保护凭据列表和状态
- Per-credential 刷新锁：不同凭据并行刷新
- 统计数据 debounce：60s 批量写入
- 凭据清理后台任务复用 `PurgeInvalid()`，与 Admin 手动清理保持同一套判定逻辑

## 可观测性

- 结构化日志（charmbracelet/log）
- Admin API：实时状态查询
- 统计持久化：重启后保留历史数据
- 挂起恢复摘要：最近一轮检查时间、恢复数量、仍挂起数量、失败数量
