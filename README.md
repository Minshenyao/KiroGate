# KiroGate

A lightweight Kiro API proxy server implemented in Go.

> Optimized and upgraded based on [kiro.rs](https://github.com/hank9999/kiro.rs)

<div align="center">

[![Go Version](https://img.shields.io/badge/Go-1.24+-00ADD8?style=for-the-badge&logo=go)](https://golang.org)
[![License](https://img.shields.io/badge/License-MIT-green.svg?style=for-the-badge)](LICENSE)
[![Build Status](https://img.shields.io/badge/Build-Passing-brightgreen?style=for-the-badge)](https://github.com)
[![Based on](https://img.shields.io/badge/Based%20on-kiro.rs-orange?style=for-the-badge)](https://github.com/hank9999/kiro.rs)

[Features](#features) • [Quick Start](#quick-start) • [Configuration](#configuration) • [Admin Console](#admin-console) • [License](#license)

**[中文文档](README_CN.md)** | **English**

</div>

---

## Features

- 🔄 **Multi-Account Management** - Support multiple accounts with automatic rotation
- 🔑 **Auto Token Refresh** - Automatic token refresh and failure retry mechanism
- ⚖️ **Load Balancing** - Priority mode and balanced mode for account rotation
- 🌊 **Streaming Support** - Full support for streaming responses
- 🛡️ **Auto Recovery** - Automatic health check and account recovery
- 🎛️ **Web Admin Console** - Beautiful web interface for account management
- 📊 **Real-time Statistics** - Monitor account status and usage in real-time

## Quick Start

### 1. Build

```bash
cd cmd/kiro-server
go build -trimpath -ldflags="-s -w" -o ../../kiro-server
```

### 2. Configuration

Create `config.json`:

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

**Configuration Options:**

| Field | Description | Default |
|-------|-------------|---------|
| `host` | Server listening address | `127.0.0.1` |
| `port` | Server listening port | `8990` |
| `apiKey` | Client API key (required) | - |
| `adminApiKey` | Admin console API key | - |
| `region` | AWS region | `us-east-1` |
| `loadBalancingMode` | Load balancing mode: `priority` or `balanced` | `priority` |

Create `credentials.json`:

```json
[
  {
    "id": 1,
    "email": "user@example.com",
    "refreshToken": "your-refresh-token",
    "authMethod": "social",
    "priority": 0
  }
]
```

**Credential Fields:**

| Field | Description |
|-------|-------------|
| `id` | Unique identifier for the account |
| `email` | Account email address |
| `refreshToken` | Token for automatic refresh |
| `authMethod` | Authentication method: `social`, `idc`, or `api_key` |
| `priority` | Priority level (lower number = higher priority) |

### Credentials Storage Modes

#### Single File Mode (Default)

Store all credentials in one `credentials.json` file (array format):

```bash
./kiro-server -c config.json --credentials credentials.json
```

#### Directory Mode

Store each credential in a separate file. Add `credentialsDir` to `config.json`:

```json
{
  "credentialsDir": "./credentials"
}
```

Each credential will be stored as `<id>-<slug>.json`:

```json
{
  "id": 1,
  "email": "user@example.com",
  "refreshToken": "your-refresh-token",
  "authMethod": "social",
  "priority": 0
}
```

**Benefits:**
- Easier to manage multiple accounts
- Individual file operations (add/remove/edit)
- Automatic cleanup of invalid credentials
- Statistics stored separately in `_stats.json`

### 3. Run

```bash
./kiro-server -c config.json --credentials credentials.json
```

### 4. Access

- **API Endpoint**: `http://127.0.0.1:8990/v1/messages`
- **Admin Console**: `http://127.0.0.1:8990/admin`

## Load Balancing Modes

### Priority Mode

Accounts are used in order of their `priority` value (lowest first). The system only switches to the next account when the current one becomes unavailable.

**Use Case**: When you have primary and backup accounts and want to prioritize certain accounts.

### Balanced Mode

Requests are evenly distributed across all available accounts to achieve load balancing.

**Use Case**: When all accounts have equal weight and you want to distribute load evenly to avoid overloading a single account.

## Auto Recovery Mechanism

- **Auto Token Refresh**: Automatically refreshes tokens when they expire
- **Failure Retry**: Automatically retries on temporary errors (429, 503)
- **Account Self-Healing**: Accounts with 3 consecutive failures are temporarily disabled and periodically checked for recovery
- **Suspended Detection**: Automatically detects and attempts to recover suspended accounts

## Admin Console

Access `http://127.0.0.1:8990/admin` to:

- View all account statuses and statistics
- Add, delete, enable, or disable accounts
- Manually refresh tokens
- Switch load balancing modes
- Check account quotas
- Manually trigger suspended account detection

## API Endpoints

| Endpoint | Method | Description |
|----------|--------|-------------|
| `/healthz` | GET | Health check |
| `/v1/models` | GET | List available models |
| `/v1/messages` | POST | Messages API (streaming/non-streaming) |
| `/v1/messages/count_tokens` | POST | Token counting |
| `/cc/v1/messages` | POST | Claude Code messages API |
| `/api/admin/credentials` | GET/POST | Credential management |
| `/api/admin/credentials/:id` | DELETE | Delete credential |
| `/api/admin/credentials/:id/balance` | GET | Query balance |
| `/api/admin/config/load-balancing` | GET/PUT | Load balancing configuration |
| `/admin` | GET | Admin web UI |

## Authentication Methods

### 1. Social (Refresh Token)

```json
{
  "id": 1,
  "email": "user@example.com",
  "refreshToken": "...",
  "authMethod": "social",
  "priority": 0
}
```

### 2. IdC (Builder-ID / IAM)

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

## Project Structure

```
KiroGate/
├── cmd/kiro-server/      # Main application entry
├── internal/             # Internal implementation
│   ├── api/             # API handlers
│   ├── admin/           # Admin console
│   ├── config/          # Configuration management
│   ├── service/         # Core services
│   └── ...
├── docs/                # Documentation
├── config.json          # Configuration file
└── credentials.json     # Credentials file
```

## Testing

```bash
go test ./...
```

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

## Acknowledgments

This project is optimized and upgraded based on [kiro.rs](https://github.com/hank9999/kiro.rs). Special thanks to the original author for their excellent work.

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

## Author

**Minshenyao**

---

<div align="center">

Made with ❤️ by Minshenyao

</div>
