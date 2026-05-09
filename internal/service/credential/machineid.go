package credential

import (
	"strings"
	"sync"

	"github.com/anthropics/kiro-api-go/internal/config"
	"github.com/anthropics/kiro-api-go/internal/platform/identity"
	"github.com/anthropics/kiro-api-go/internal/platform/logging"
)

var machineLogger = logging.Logger

var (
	fallbackMachineIDs    = map[int64]string{}
	fallbackMachineIDsMu  sync.Mutex
	fallbackWarnedCredIDs = map[int64]struct{}{}
)

func GenerateMachineID(cfg Config, cred Credential) string {
	if normalized, ok := normalizeMachineID(cred.MachineID); ok {
		return normalized
	}
	if normalized, ok := normalizeMachineID(cfg.MachineID); ok {
		return normalized
	}

	// 互斥：API Key 凭据用 kiroApiKey 派生；OAuth 凭据用 refreshToken
	if cred.IsAPIKeyCredential() {
		if key := strings.TrimSpace(cred.KiroAPIKey); key != "" {
			return deriveMachineID("KiroAPIKey/" + key)
		}
	} else if token := strings.TrimSpace(cred.RefreshToken); token != "" {
		return deriveMachineID("KotlinNativeAPI/" + token)
	}

	return fallbackMachineID(cred)
}

// fallbackMachineID 为缺失派生材料的凭据生成随机兜底 ID，按凭据 ID 进程内缓存
// 同一凭据多次调用返回相同值；不同凭据互不相同；进程重启会重新生成。
// 每个凭据首次生成会 warn 一次。
func fallbackMachineID(cred Credential) string {
	key := cred.ID
	fallbackMachineIDsMu.Lock()
	defer fallbackMachineIDsMu.Unlock()

	if existing, ok := fallbackMachineIDs[key]; ok {
		return existing
	}

	derived := deriveMachineID("KiroFallback/" + newUUID())
	fallbackMachineIDs[key] = derived

	if _, warned := fallbackWarnedCredIDs[key]; !warned {
		fallbackWarnedCredIDs[key] = struct{}{}
		machineLogger.Warn("凭据缺少派生材料（kiroApiKey/refreshToken 均不可用），使用随机兜底 machineId（进程内稳定）", "credential_id", cred.ID)
	}
	return derived
}

func normalizeMachineID(v string) (string, bool) {
	v = strings.TrimSpace(v)
	if len(v) == 64 && isHexString(v) {
		return strings.ToLower(v), true
	}

	noDash := strings.ReplaceAll(v, "-", "")
	if len(noDash) == 32 && isHexString(noDash) {
		noDash = strings.ToLower(noDash)
		return noDash + noDash, true
	}

	return "", false
}

func isHexString(v string) bool {
	for _, ch := range v {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'f' || ch >= 'A' && ch <= 'F') {
			return false
		}
	}
	return true
}

func newUUID() string {
	return identity.NewUUID()
}

type _ConfigSentinel = config.Config
