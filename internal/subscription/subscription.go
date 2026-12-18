package subscription

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	defaultQuotaGB int64 = 3072
	minQuotaGB     int64 = 10
	maxQuotaGB     int64 = 102400
)

var (
	mu sync.Mutex

	ErrTemplateNotReady = errors.New("clash template not found")
	ErrInvalidQuota     = errors.New("quota_gb must be between 10 and 102400")
)

type State struct {
	Token          string `json:"token"`
	QuotaGB        int64  `json:"quota_gb"`
	TokenUpdatedAt string `json:"token_updated_at"`
	ResetCount     int    `json:"reset_count"`
}

type TrafficStats struct {
	Available    bool   `json:"available"`
	Interface    string `json:"interface"`
	MonthRXBytes int64  `json:"month_rx_bytes"`
	MonthTXBytes int64  `json:"month_tx_bytes"`
	MonthTotal   int64  `json:"month_total_bytes"`
	DayRXBytes   int64  `json:"day_rx_bytes"`
	DayTXBytes   int64  `json:"day_tx_bytes"`
	DayTotal     int64  `json:"day_total_bytes"`
	UpdatedAt    string `json:"updated_at"`
	ExpireUnix   int64  `json:"expire_unix"`
}

type NodeSummary struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Port int    `json:"port"`
}

func subDir() string {
	if v := os.Getenv("KOMARI_SUB_DIR"); v != "" {
		return v
	}
	return filepath.Join(".", "data", "sub")
}

func statePath() string {
	return filepath.Join(subDir(), "state.json")
}

func templatePath() string {
	return filepath.Join(subDir(), "clash-template.yaml")
}

func vnstatPath() string {
	return filepath.Join(subDir(), "vnstat.json")
}

func shanghaiNowStr() string {
	loc := time.FixedZone("Asia/Shanghai", 8*3600)
	return time.Now().In(loc).Format("2006-01-02 15:04:05")
}

func generateToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func saveStateLocked(st State) error {
	dir := subDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".state-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return os.Rename(tmpName, statePath())
}

func loadOrInitStateLocked() (State, error) {
	raw, err := os.ReadFile(statePath())
	if err == nil {
		var st State
		if jsonErr := json.Unmarshal(raw, &st); jsonErr == nil && st.Token != "" {
			if st.QuotaGB < minQuotaGB || st.QuotaGB > maxQuotaGB {
				st.QuotaGB = defaultQuotaGB
			}
			return st, nil
		}
	} else if !os.IsNotExist(err) {
		return State{}, err
	}

	tok, err := generateToken()
	if err != nil {
		return State{}, err
	}
	st := State{
		Token:          tok,
		QuotaGB:        defaultQuotaGB,
		TokenUpdatedAt: shanghaiNowStr(),
		ResetCount:     0,
	}
	if err := saveStateLocked(st); err != nil {
		return State{}, err
	}
	return st, nil
}

// GetState returns the current subscription state, initializing it on first access.
func GetState() (State, error) {
	mu.Lock()
	defer mu.Unlock()
	return loadOrInitStateLocked()
}

// VerifyToken checks the provided subscription token in constant time.
func VerifyToken(candidate string) bool {
	if candidate == "" {
		return false
	}
	mu.Lock()
	st, err := loadOrInitStateLocked()
	mu.Unlock()
	if err != nil || st.Token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(st.Token)) == 1
}

// ResetToken rotates the subscription token immediately invalidating the old URL.
func ResetToken() (State, error) {
	mu.Lock()
	defer mu.Unlock()
	st, err := loadOrInitStateLocked()
	if err != nil {
		return State{}, err
	}
	tok, err := generateToken()
	if err != nil {
		return State{}, err
	}
	st.Token = tok
	st.TokenUpdatedAt = shanghaiNowStr()
	st.ResetCount++
	if err := saveStateLocked(st); err != nil {
		return State{}, err
	}
	return st, nil
}

// UpdateQuotaGB updates the monthly traffic quota in GB.
func UpdateQuotaGB(gb int64) (State, error) {
	if gb < minQuotaGB || gb > maxQuotaGB {
		return State{}, ErrInvalidQuota
	}
	mu.Lock()
	defer mu.Unlock()
	st, err := loadOrInitStateLocked()
	if err != nil {
		return State{}, err
	}
	st.QuotaGB = gb
	if err := saveStateLocked(st); err != nil {
		return State{}, err
	}
	return st, nil
}

func nextMonthFirstUTC() int64 {
	now := time.Now().UTC()
	y, m, _ := now.Date()
	if m == time.December {
		return time.Date(y+1, time.January, 1, 0, 0, 0, 0, time.UTC).Unix()
	}
	return time.Date(y, m+1, 1, 0, 0, 0, 0, time.UTC).Unix()
}

type vnstatDoc struct {
	Interfaces []struct {
		Name    string `json:"name"`
		Updated struct {
			Timestamp int64 `json:"timestamp"`
		} `json:"updated"`
		Traffic struct {
			Day []struct {
				Timestamp int64 `json:"timestamp"`
				RX        int64 `json:"rx"`
				TX        int64 `json:"tx"`
			} `json:"day"`
			Month []struct {
				Timestamp int64 `json:"timestamp"`
				RX        int64 `json:"rx"`
				TX        int64 `json:"tx"`
			} `json:"month"`
		} `json:"traffic"`
	} `json:"interfaces"`
}

// ReadTraffic parses vnstat.json if present; missing/invalid files degrade gracefully to zeros.
func ReadTraffic() TrafficStats {
	stats := TrafficStats{
		ExpireUnix: nextMonthFirstUTC(),
	}
	raw, err := os.ReadFile(vnstatPath())
	if err != nil {
		return stats
	}
	var doc vnstatDoc
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Interfaces) == 0 {
		return stats
	}
	iface := doc.Interfaces[0]
	stats.Available = true
	stats.Interface = iface.Name

	if n := len(iface.Traffic.Month); n > 0 {
		latest := iface.Traffic.Month[n-1]
		stats.MonthRXBytes = latest.RX
		stats.MonthTXBytes = latest.TX
		stats.MonthTotal = latest.RX + latest.TX
	}
	if n := len(iface.Traffic.Day); n > 0 {
		latest := iface.Traffic.Day[n-1]
		stats.DayRXBytes = latest.RX
		stats.DayTXBytes = latest.TX
		stats.DayTotal = latest.RX + latest.TX
	}
	if iface.Updated.Timestamp > 0 {
		loc := time.FixedZone("Asia/Shanghai", 8*3600)
		stats.UpdatedAt = time.Unix(iface.Updated.Timestamp, 0).In(loc).Format("2006-01-02 15:04:05")
	}
	return stats
}

// ReadTemplate returns the raw Clash YAML template from disk.
func ReadTemplate() ([]byte, error) {
	raw, err := os.ReadFile(templatePath())
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrTemplateNotReady
		}
		return nil, err
	}
	return raw, nil
}

// ReadNodesSummary extracts only non-sensitive node metadata (name, type, port).
func ReadNodesSummary() []NodeSummary {
	raw, err := ReadTemplate()
	if err != nil {
		return []NodeSummary{}
	}
	var parsed struct {
		Proxies []struct {
			Name string `yaml:"name"`
			Type string `yaml:"type"`
			Port int    `yaml:"port"`
		} `yaml:"proxies"`
	}
	if err := yaml.Unmarshal(raw, &parsed); err != nil {
		return []NodeSummary{}
	}
	out := make([]NodeSummary, 0, len(parsed.Proxies))
	for _, p := range parsed.Proxies {
		if p.Name == "" {
			continue
		}
		out = append(out, NodeSummary{
			Name: p.Name,
			Type: p.Type,
			Port: p.Port,
		})
	}
	return out
}

// QuotaBytes converts GB to binary bytes (GiB) to match Clash Subscription-Userinfo display.
func QuotaBytes(quotaGB int64) int64 {
	return quotaGB * 1024 * 1024 * 1024
}

// FormatSubscriptionUserinfo builds the Clash Subscription-Userinfo header value.
func FormatSubscriptionUserinfo(stats TrafficStats, quotaGB int64) string {
	return fmt.Sprintf(
		"upload=%d; download=%d; total=%d; expire=%d",
		stats.MonthTXBytes,
		stats.MonthRXBytes,
		QuotaBytes(quotaGB),
		stats.ExpireUnix,
	)
}
