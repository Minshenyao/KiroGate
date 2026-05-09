# 配置文件说明

本文说明 `config.json` 的加载方式、字段含义、默认值，以及代码已经支持但示例文件里不一定出现的配置项。

## 1. 加载方式

启动命令：

```bash
./kiro-server -c config.json --credentials credentials.json
```

说明：

- `-c` / `--config`：指定主配置文件路径，默认是 `config.json`
- `--credentials`：指定凭据文件路径，默认是 `credentials.json`
- 如果 `config.json` 不存在或为空，程序会先用内置默认值启动配置对象
- 但 `apiKey` 仍然必须提供，否则启动会直接退出

代码位置：

- 配置加载：[internal/config/config.go](../internal/config/config.go)
- 启动入口：[cmd/kiro-server/main.go](../cmd/kiro-server/main.go)

## 2. 最小可用示例

```json
{
  "apiKey": "sk-your-client-key",
  "loadBalancingMode": "priority"
}
```

最小配置下，其余字段会走默认值：

- `host`: `127.0.0.1`
- `port`: `8990`
- `region`: `us-east-1`
- `authRegion`: 跟随 `region`
- `apiRegion`: 跟随 `region`
- `loadBalancingMode`: `priority`
- `extractThinking`: `true`
- `defaultEndpoint`: `ide`

## 3. 完整示例

```json
{
  "host": "127.0.0.1",
  "port": 8990,
  "apiKey": "sk-your-client-api-key",
  "adminApiKey": "sk-your-admin-api-key",
  "region": "us-east-1",
  "authRegion": "us-east-1",
  "apiRegion": "us-east-1",
  "kiroVersion": "0.11.107",
  "machineId": "",
  "systemVersion": "darwin#24.6.0",
  "nodeVersion": "22.22.0",
  "tlsBackend": "rustls",
  "proxyUrl": "",
  "proxyUsername": "",
  "proxyPassword": "",
  "countTokensApiUrl": "",
  "countTokensApiKey": "",
  "countTokensAuthType": "x-api-key",
  "loadBalancingMode": "priority",
  "extractThinking": true,
  "defaultEndpoint": "ide",
  "refreshAllOnStartup": false,
  "forceRefreshBeforeRequest": false,
  "suspendedRecoveryIntervalSeconds": 300,
  "suspendedRecoveryTimeoutSeconds": 70,
  "suspendedRecoveryWorkers": 8,
  "credentialsDir": ""
}
```

## 4. 字段说明

### 基础服务字段

`host`

- 类型：`string`
- 默认值：`127.0.0.1`
- 作用：HTTP 服务监听地址

`port`

- 类型：`int`
- 默认值：`8990`
- 作用：HTTP 服务监听端口

`apiKey`

- 类型：`string`
- 默认值：无
- 作用：客户端访问 `/v1/*` 和 `/cc/v1/*` 接口时使用的 API Key
- 注意：这是必填项，未设置会导致程序退出

`adminApiKey`

- 类型：`string`
- 默认值：空
- 作用：启用 Admin API 和 `/admin` 页面
- 注意：为空时管理界面和管理接口都不会注册

### 区域与上游身份字段

`region`

- 类型：`string`
- 默认值：`us-east-1`
- 作用：全局默认区域

`authRegion`

- 类型：`string`
- 默认值：为空时跟随 `region`
- 作用：OAuth / IDC 刷新 token 时使用的区域

`apiRegion`

- 类型：`string`
- 默认值：为空时跟随 `region`
- 作用：消息请求、MCP、余额查询等上游 API 调用区域

`kiroVersion`

- 类型：`string`
- 默认值：`0.11.107`
- 作用：拼接到上游请求头中的 Kiro 版本标识

`machineId`

- 类型：`string`
- 默认值：空
- 作用：全局 machine ID
- 说明：这是代码支持但当前示例文件未必会显式填写的字段
- 优先级：凭据自身的 `machineId` 高于这里的全局 `machineId`
- 建议：如果你希望所有凭据都固定使用同一个 machine ID，可以在这里配置

`systemVersion`

- 类型：`string`
- 默认值：内置池随机一个值，目前是 `darwin#24.6.0` 或 `win32#10.0.22631`
- 作用：拼接到上游 `user-agent`
- 建议：生产环境最好显式填写，避免不同启动实例之间不一致

`nodeVersion`

- 类型：`string`
- 默认值：`22.22.0`
- 作用：拼接到上游 `user-agent`

`tlsBackend`

- 类型：`string`
- 默认值：`rustls`
- 作用：当前版本仅保存在配置对象中，主要用于兼容和标识
- 注意：现有请求链路没有根据这个字段切换 Go 的 TLS 实现

### 请求行为字段

`loadBalancingMode`

- 类型：`string`
- 默认值：`priority`
- 可选值：`priority`、`balanced`
- 作用：
  - `priority`：按 `priority` 数字从小到大选择凭据
  - `balanced`：优先选历史成功次数更少的凭据

`extractThinking`

- 类型：`bool`
- 默认值：`true`
- 作用：预留的 thinking 相关配置字段
- 说明：当前版本配置加载了这个字段，但主请求链路没有直接按它分支

`defaultEndpoint`

- 类型：`string`
- 默认值：`ide`
- 作用：未在凭据上单独指定 `endpoint` 时，使用的默认端点
- 注意：当前实现里已注册的端点只有 `ide`

`refreshAllOnStartup`

- 类型：`bool`
- 默认值：`false`
- 作用：服务启动时先把当前候选凭据全部强制 refresh 一遍
- 适用场景：希望启动后第一波请求更稳

`forceRefreshBeforeRequest`

- 类型：`bool`
- 默认值：`false`
- 作用：每次请求前都强制 refresh，而不是复用未过期 access token
- 注意：会显著增加 refresh 请求量，通常不建议默认开启

`suspendedRecoveryIntervalSeconds`

- 类型：`int`
- 默认值：`300`
- 最小值：`60`
- 作用：后台自动检测 suspended 凭据可用性的基础间隔秒数
- 说明：首次进入挂起后按该间隔调度；若仍挂起或探测失败，会按 2 倍退避增长，最大到 1 小时
- 说明：Admin 手动“检测挂起”不受退避限制，会立即强制检测所有当前挂起凭据

`suspendedRecoveryWorkers`

- 类型：`int`
- 默认值：`8`
- 范围：`1` 到 `64`
- 作用：后台/手动检测 suspended 凭据时的最大并发数
- 建议：凭据数量较大或代理较慢时可适当调高，但过高会增加上游探测压力

`suspendedRecoveryTimeoutSeconds`

- 类型：`int`
- 默认值：`70`
- 范围：`5` 到 `300`
- 作用：单个 suspended 凭据可用性探测的超时时间
- 建议：代理链路慢时可调高；希望快速跳过无响应账号时可调低

### 代理与网络字段

`proxyUrl`

- 类型：`string`
- 默认值：空
- 作用：为全局上游请求指定代理
- 示例：`http://127.0.0.1:7890`、`socks5://127.0.0.1:7890`

`proxyUsername`

- 类型：`string`
- 默认值：空
- 作用：全局代理用户名

`proxyPassword`

- 类型：`string`
- 默认值：空
- 作用：全局代理密码

说明：

- 全局代理会用于 token 刷新、消息请求、MCP 请求、远程 `count_tokens`
- 如果某个凭据自身配置了 `proxyUrl`，则优先使用凭据级代理
- `direct` 这个特殊值只在凭据级代理里有明确逻辑，主配置里的 `proxyUrl` 不建议写 `direct`

### 远程 count_tokens 字段

`countTokensApiUrl`

- 类型：`string`
- 默认值：空
- 作用：启用外部 `count_tokens` 服务
- 行为：设置后，本地 token 估算会优先调用远程服务，失败时回退本地估算

`countTokensApiKey`

- 类型：`string`
- 默认值：空
- 作用：远程 `count_tokens` 服务的认证密钥

`countTokensAuthType`

- 类型：`string`
- 默认值：`x-api-key`
- 可选值：`x-api-key`、`bearer`
- 作用：
  - `x-api-key`：请求头写成 `x-api-key: <key>`
  - `bearer`：请求头写成 `Authorization: Bearer <key>`

### 凭据存储字段

`credentialsDir`

- 类型：`string`
- 默认值：空
- 作用：启用“目录模式”凭据存储
- 行为：
  - 设置后，程序会忽略 `--credentials` 指向的单文件写回方式
  - 改为从目录中读取多个 `.json` 凭据文件
  - 每个凭据单独落盘成 `<id>-<slug>.json`
  - 统计文件写到目录下的 `_stats.json`
  - 明确失效的凭据文件会由后台任务每 3 小时自动清理一次

适用场景：

- 凭据量较多
- 希望单账号单文件管理
- 希望导入、清理、脚本批量处理更方便

## 5. 代码支持但常被漏掉的配置项

下面这些字段，代码已经支持，但很多人只看当前 `config.json` 时会漏掉：

- `machineId`
- `tlsBackend`
- `countTokensApiUrl`
- `countTokensApiKey`
- `countTokensAuthType`
- `credentialsDir`
- `authRegion`
- `apiRegion`

## 6. 常用配置组合

### 单文件凭据模式

```json
{
  "apiKey": "sk-client",
  "adminApiKey": "sk-admin",
  "loadBalancingMode": "priority",
  "extractThinking": true
}
```

配套启动：

```bash
./kiro-server -c config.json --credentials credentials.json
```

### 目录凭据模式

```json
{
  "apiKey": "sk-client",
  "adminApiKey": "sk-admin",
  "credentialsDir": "./results",
  "loadBalancingMode": "priority"
}
```

说明：

- 启动时会扫描 `./results/*.json`
- 运行时对凭据的增删改会直接写回该目录
- disabled 且 `disabledReason` 为 `too_many_failures` 或 `invalid_grant` 的凭据会被定时清理

### 启用远程 count_tokens

```json
{
  "apiKey": "sk-client",
  "countTokensApiUrl": "https://example.com/v1/messages/count_tokens",
  "countTokensApiKey": "sk-remote",
  "countTokensAuthType": "bearer"
}
```

## 7. 配置优先级与补充说明

### 区域字段优先级

- 凭据级 `authRegion` > 凭据级 `region` > 配置级 `authRegion` > 配置级 `region`
- 凭据级 `apiRegion` > 配置级 `apiRegion` > 配置级 `region`

### machineId 优先级

- 凭据级 `machineId` > 配置级 `machineId` > 按 `refreshToken` / `kiroApiKey` 派生 > 随机兜底

### 代理优先级

- 凭据级代理 > 配置级代理 > 不走代理

### 凭据来源优先级

- 如果设置了 `credentialsDir`，优先使用目录模式
- 否则使用 `--credentials` 指定的文件

### 失效凭据清理

- 后台每 3 小时执行一次清理，复用 Admin 的 `PurgeInvalid` 判定逻辑
- 清理对象：`disabled == true` 且 `disabledReason` 是 `too_many_failures` 或 `invalid_grant`
- 保留对象：suspended、quotaExhausted、rateLimited、手动禁用（`disabledReason=manual`）等可能恢复或需要人工确认的凭据
- 目录模式下会删除对应 `<id>-<slug>.json` 文件；单文件模式下会重写 `credentials.json`
- `disabledReason` 会写入凭据 JSON，用于服务重启后继续识别明确失效凭据

### 环境变量补充

下面这个不是 `config.json` 字段，但和运行行为强相关：

- `KIRO_API_KEY`

行为：

- 如果设置了 `KIRO_API_KEY` 环境变量，程序会在启动时额外插入一个高优先级 API Key 凭据
- 这个环境变量不是配置文件字段，但会影响凭据池选择顺序

## 8. 当前版本的注意事项

- `defaultEndpoint` 当前只实现了 `ide`
- `tlsBackend` 当前没有驱动 Go 侧 TLS 行为切换
- `extractThinking` 字段当前已进入配置对象，但主链路没有直接读取它
- `systemVersion` 如果不显式填写，默认值带随机性，建议在生产环境固定
- Admin 翻页不会自动查询上游额度；只有手动点单凭据“加载”或工具栏“加载本页额度”才会触发 `/balance`
