# 部署指南

## 生产环境部署

### 1. 编译优化版本

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o kiro-server ./cmd/kiro-server
```

参数说明：
- `CGO_ENABLED=0`: 静态编译，无需 libc 依赖
- `-trimpath`: 移除文件路径信息
- `-ldflags="-s -w"`: 去除调试信息，减小体积

### 2. 配置文件

生产环境 `config.json` 示例：

```json
{
  "host": "0.0.0.0",
  "port": 8990,
  "apiKey": "sk-prod-client-key-change-me",
  "adminApiKey": "sk-prod-admin-key-change-me",
  "region": "us-east-1",
  "loadBalancingMode": "priority",
  "extractThinking": true,
  "refreshAllOnStartup": true,
  "suspendedRecoveryIntervalSeconds": 300,
  "suspendedRecoveryTimeoutSeconds": 70,
  "suspendedRecoveryWorkers": 8
}
```

### 3. Systemd 服务

创建 `/etc/systemd/system/kiro-api.service`：

```ini
[Unit]
Description=Kiro API Go Server
After=network.target

[Service]
Type=simple
User=kiro
Group=kiro
WorkingDirectory=/opt/kiro-api
ExecStart=/opt/kiro-api/kiro-server -c /opt/kiro-api/config.json --credentials /opt/kiro-api/credentials.json
Restart=always
RestartSec=10
StandardOutput=journal
StandardError=journal

# 安全加固
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/opt/kiro-api

[Install]
WantedBy=multi-user.target
```

启动服务：

```bash
sudo systemctl daemon-reload
sudo systemctl enable kiro-api
sudo systemctl start kiro-api
sudo systemctl status kiro-api
```

### 4. Docker 部署

创建 `Dockerfile`：

```dockerfile
FROM golang:1.24-alpine AS builder
WORKDIR /build
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/kiro-server ./cmd/kiro-server
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /kiro-server ./cmd/kiro-server

FROM alpine:latest
RUN apk --no-cache add ca-certificates tzdata
WORKDIR /app
COPY --from=builder /kiro-server .
EXPOSE 8990
ENTRYPOINT ["/app/kiro-server"]
CMD ["-c", "/app/config.json", "--credentials", "/app/credentials.json"]
```

构建和运行：

```bash
docker build -t kiro-api-go .
docker run -d \
  --name kiro-api \
  -p 8990:8990 \
  -v $(pwd)/config.json:/app/config.json:ro \
  -v $(pwd)/credentials.json:/app/credentials.json \
  -v $(pwd)/stats.json:/app/stats.json \
  --restart unless-stopped \
  kiro-api-go
```

### 5. Nginx 反向代理

```nginx
upstream kiro_backend {
    server 127.0.0.1:8990;
}

server {
    listen 443 ssl http2;
    server_name api.example.com;

    ssl_certificate /path/to/cert.pem;
    ssl_certificate_key /path/to/key.pem;

    location / {
        proxy_pass http://kiro_backend;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        
        # 流式响应
        proxy_buffering off;
        proxy_cache off;
        
        # 超时设置
        proxy_connect_timeout 60s;
        proxy_send_timeout 900s;
        proxy_read_timeout 900s;
    }
}
```

### 6. 监控和日志

#### 日志级别

通过环境变量设置：

```bash
export LOG_LEVEL=info  # debug, info, warn, error
./kiro-server -c config.json --credentials credentials.json
```

#### 健康检查

```bash
curl http://localhost:8990/healthz
```

#### Prometheus 监控（可选）

Admin API 提供实时指标：

```bash
curl -H "x-api-key: sk-admin-key" http://localhost:8990/api/admin/credentials
```

其中 `suspendedRecovery` 字段可用于观察最近一轮挂起恢复检测的运行状态、恢复数量和失败数量。

### 7. 安全建议

1. **API Key 管理**
   - 使用强随机密钥（至少 32 字符）
   - 定期轮换 API Key
   - 不要在代码中硬编码

2. **凭据文件保护**
   ```bash
   chmod 600 credentials.json
   chown kiro:kiro credentials.json
   ```

3. **网络隔离**
   - 仅暴露必要端口
   - 使用防火墙限制访问
   - Admin 端口建议仅内网访问

4. **HTTPS**
   - 生产环境必须使用 HTTPS
   - 使用 Let's Encrypt 或商业证书

### 8. 备份

定期备份：
- `credentials.json`: 凭据配置
- `stats.json`: 统计数据
- `config.json`: 服务配置
- 如果使用 `credentialsDir`，备份整个凭据目录（包含 `_stats.json`）

```bash
#!/bin/bash
BACKUP_DIR="/backup/kiro-api/$(date +%Y%m%d)"
mkdir -p "$BACKUP_DIR"
cp /opt/kiro-api/{credentials.json,stats.json,config.json} "$BACKUP_DIR/"
```

说明：服务会每 3 小时自动清理明确失效凭据（`too_many_failures` / `invalid_grant`）。如果使用目录模式，清理会删除对应凭据文件；备份策略需要接受这一行为，或在清理前保留外部快照。

### 9. 性能调优

#### Go 运行时参数

```bash
GOMAXPROCS=4 ./kiro-server -c config.json --credentials credentials.json
```

#### 系统限制

编辑 `/etc/security/limits.conf`：

```
kiro soft nofile 65536
kiro hard nofile 65536
```

### 10. 故障排查

#### 查看日志

```bash
# Systemd
sudo journalctl -u kiro-api -f

# Docker
docker logs -f kiro-api
```

#### 常见问题

1. **Token 刷新失败**
   - 检查凭据是否有效
   - 查看 `stats.json` 中的失败计数
   - Admin UI 查看禁用原因

2. **429 Too Many Requests**
   - 检查负载均衡模式
   - 增加凭据数量
   - 查看 rate limit 状态

3. **挂起账号恢复较慢**
   - 检查 `suspendedRecoveryIntervalSeconds`
   - 检查 `suspendedRecoveryTimeoutSeconds`
   - 在 Admin 点击“检测挂起”强制立即扫描
   - 若挂起数量较多，可适当提高 `suspendedRecoveryWorkers`

4. **连接超时**
   - 检查代理配置
   - 验证网络连通性
   - 调整超时参数
