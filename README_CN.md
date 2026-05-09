# KiroGate

一个轻量级的 Kiro API 代理服务器，使用 Go 语言实现。

> 基于 [kiro.rs](https://github.com/hank9999/kiro.rs) 优化升级

<div align="center">

[![Go Version](https://img.shields.io/badge/Go-1.24+-00ADD8?style=for-the-badge&logo=go)](https://golang.org)
[![License](https://img.shields.io/badge/License-MIT-green.svg?style=for-the-badge)](LICENSE)
[![Build Status](https://img.shields.io/badge/Build-Passing-brightgreen?style=for-the-badge)](https://github.com)
[![Based on](https://img.shields.io/badge/Based%20on-kiro.rs-orange?style=for-the-badge)](https://github.com/hank9999/kiro.rs)

[功能特性](#功能特性) • [快速开始](#快速开始) • [配置说明](#配置说明) • [管理控制台](#管理控制台) • [许可证](#许可证)

**中文** | **[English](README.md)**

</div>

---

## 功能特性

- 🔄 **多账号管理** - 支持多账号自动轮询
- 🔑 **自动刷新令牌** - 自动刷新 Token 和失败重试机制
- ⚖️ **负载均衡** - 支持优先级模式和均衡模式的账号轮询
- 🌊 **流式响应** - 完整支持流式响应
- 🛡️ **自动恢复** - 自动健康检查和账号恢复
- 🎛️ **Web 管理控制台** - 美观的 Web 界面进行账号管理
- 📊 **实时统计** - 实时监控账号状态和使用情况

## 快速开始

### 1. 编译

```bash
cd cmd/kiro-server
go build -trimpath -ldflags="-s -w" -o ../../kiro-server
```

### 2. 配置

创建 `config.json`：

```json
{
  "host": "127.0.0.1",
  "port": 8990,
  "apiKey": "sk-your-client-key",
  "adminApiKey": "sk-your-admin-key",
  "region": "us-east-1",
  "loadBalancingMode": "priority"
}
```

**配置选项说明：**

| 字段 | 说明 | 默认值 |
|------|------|--------|
| `host` | 服务监听地址 | `127.0.0.1` |
| `port` | 服务监听端口 | `8990` |
| `apiKey` | 客户端 API 密钥（必填） | - |
| `adminApiKey` | 管理控制台 API 密钥 | - |
| `region` | AWS 区域 | `us-east-1` |
| `loadBalancingMode` | 负载均衡模式：`priority` 或 `balanced` | `priority` |

创建 `credentials.json`：

```json
[
  {
    "id": 1,
    "email": "user@example.com",
    "refreshToken": "你的刷新令牌",
    "authMethod": "social",
    "priority": 0
  }
]
```

**凭据字段说明：**

| 字段 | 说明 |
|------|------|
| `id` | 账号唯一标识 |
| `email` | 账号邮箱地址 |
| `refreshToken` | 用于自动刷新的令牌 |
| `authMethod` | 认证方式：`social`、`idc` 或 `api_key` |
| `priority` | 优先级（数字越小优先级越高） |

### 凭据存储模式

#### 单文件模式（默认）

将所有凭据存储在一个 `credentials.json` 文件中（数组格式）：

```bash
./kiro-server -c config.json --credentials credentials.json
```

#### 目录模式

每个凭据单独存储为一个文件。在 `config.json` 中添加 `credentialsDir`：

```json
{
  "credentialsDir": "./credentials"
}
```

每个凭据将存储为 `<id>-<slug>.json` 格式：

```json
{
  "id": 1,
  "email": "user@example.com",
  "refreshToken": "你的刷新令牌",
  "authMethod": "social",
  "priority": 0
}
```

**优势：**
- 更易于管理多个账号
- 可以单独操作每个文件（添加/删除/编辑）
- 自动清理失效凭据
- 统计数据单独存储在 `_stats.json`

### 3. 运行

```bash
./kiro-server -c config.json --credentials credentials.json
```

### 4. 访问

- **API 接口**: `http://127.0.0.1:8990/v1/messages`
- **管理控制台**: `http://127.0.0.1:8990/admin`

## 负载均衡模式

### 优先级模式（Priority Mode）

按照账号的 `priority` 值从小到大依次使用。只有当前账号不可用时，才会切换到下一个优先级的账号。

**适用场景**：有主备账号，希望优先使用某些账号。

### 均衡模式（Balanced Mode）

将请求平均分配到所有可用账号，实现负载均衡。

**适用场景**：多个账号权重相同，希望平均使用避免单个账号过载。

## 自动恢复机制

- **自动刷新令牌**：当 Token 过期时自动刷新
- **失败重试**：遇到临时错误（429、503）自动重试
- **账号自愈**：失败 3 次的账号会被暂时禁用，定期自动检测恢复
- **挂起检测**：自动检测被挂起的账号并尝试恢复

## 管理控制台

访问 `http://127.0.0.1:8990/admin` 可以：

- 查看所有账号状态和统计信息
- 添加、删除、启用、禁用账号
- 手动刷新 Token
- 切换负载均衡模式
- 查看账号额度
- 手动触发挂起账号检测

## API 端点

| 端点 | 方法 | 说明 |
|------|------|------|
| `/healthz` | GET | 健康检查 |
| `/v1/models` | GET | 列出可用模型 |
| `/v1/messages` | POST | 消息 API（流式/非流式） |
| `/v1/messages/count_tokens` | POST | Token 计数 |
| `/cc/v1/messages` | POST | Claude Code 消息 API |
| `/api/admin/credentials` | GET/POST | 凭据管理 |
| `/api/admin/credentials/:id` | DELETE | 删除凭据 |
| `/api/admin/credentials/:id/balance` | GET | 查询余额 |
| `/api/admin/config/load-balancing` | GET/PUT | 负载均衡配置 |
| `/admin` | GET | 管理 Web UI |

## 认证方式

### 1. Social（刷新令牌）

```json
{
  "id": 1,
  "email": "user@example.com",
  "refreshToken": "...",
  "authMethod": "social",
  "priority": 0
}
```

### 2. IdC（Builder-ID / IAM）

```json
{
  "id": 2,
  "refreshToken": "...",
  "clientId": "...",
  "clientSecret": "...",
  "authMethod": "idc",
  "priority": 1
}
```

### 3. API Key

```json
{
  "id": 3,
  "kiroApiKey": "ksk_...",
  "authMethod": "api_key",
  "priority": 2
}
```

## 项目结构

```
KiroGate/
├── cmd/kiro-server/      # 主程序入口
├── internal/             # 内部实现
│   ├── api/             # API 处理器
│   ├── admin/           # 管理控制台
│   ├── config/          # 配置管理
│   ├── service/         # 核心服务
│   └── ...
├── docs/                # 文档
├── config.json          # 配置文件
└── credentials.json     # 凭据文件
```

## 测试

```bash
go test ./...
```

## 贡献

欢迎贡献代码！请随时提交 Pull Request。

## 致谢

本项目基于 [kiro.rs](https://github.com/hank9999/kiro.rs) 优化升级。特别感谢原作者的出色工作。

## 许可证

本项目采用 MIT 许可证 - 详见 [LICENSE](LICENSE) 文件。

## 作者

**Minshenyao**

---

<div align="center">

Made with ❤️ by Minshenyao

</div>
