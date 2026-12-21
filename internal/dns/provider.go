package dns

import (
	"context"
	"sync"
	"time"
)

type Credentials struct {
	AccessKeyID     string
	AccessKeySecret string
}

type ZoneRef struct {
	ID           string
	Name         string
	RemoteZoneID string
}

type Provider interface {
	Kind() ProviderKind
	Capabilities() ProviderCaps
	Verify(ctx context.Context) error
	ListZones(ctx context.Context) ([]RawZone, error)
	ListRecords(ctx context.Context, zone ZoneRef) ([]RawRecord, error)
	GetRecord(ctx context.Context, zone ZoneRef, remoteID string) (RawRecord, error)
	CreateRecord(ctx context.Context, zone ZoneRef, input RecordInput) (RawRecord, string, error)
	UpdateRecord(ctx context.Context, zone ZoneRef, remoteID string, input RecordInput) (RawRecord, string, error)
	DeleteRecord(ctx context.Context, zone ZoneRef, remoteID string) (string, error)
	SetStatus(ctx context.Context, zone ZoneRef, remoteID string, status RecordStatus) (string, error)
	ListLines(ctx context.Context, zone ZoneRef) ([]LineOption, error)
	ListRecordTypes(ctx context.Context, zone ZoneRef) ([]string, error)
}

type accountGate struct {
	mu       sync.Mutex
	lastCall time.Time
}

type throttlePool struct {
	mu    sync.Mutex
	gates map[string]*accountGate
}

var defaultThrottle = &throttlePool{gates: make(map[string]*accountGate)}

func (p *throttlePool) wait(ctx context.Context, accountID string, qps int) error {
	if qps <= 0 {
		qps = 5
	}
	interval := time.Second / time.Duration(qps)

	p.mu.Lock()
	g, ok := p.gates[accountID]
	if !ok {
		g = &accountGate{}
		p.gates[accountID] = g
	}
	p.mu.Unlock()

	g.mu.Lock()
	defer g.mu.Unlock()

	now := time.Now()
	if !g.lastCall.IsZero() {
		next := g.lastCall.Add(interval)
		if next.After(now) {
			timer := time.NewTimer(next.Sub(now))
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	g.lastCall = time.Now()
	return nil
}

func runWithRetry[T any](ctx context.Context, accountID string, qps int, fn func() (T, error)) (T, error) {
	var zero T
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if err := defaultThrottle.wait(ctx, accountID, qps); err != nil {
			return zero, NewProviderError("NETWORK", "请求已取消或超时", "CANCELED", "", true)
		}
		res, err := fn()
		if err == nil {
			return res, nil
		}
		lastErr = err
		apiErr, ok := err.(*APIError)
		if !ok || !apiErr.Retryable || attempt == 2 {
			return zero, err
		}
		backoff := time.Duration(300*(attempt+1)) * time.Millisecond
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, err
		case <-timer.C:
		}
	}
	return zero, lastErr
}

var aliyunLineLabels = map[string]string{
	"default": "默认",
	"telecom": "电信",
	"unicom":  "联通",
	"mobile":  "移动",
	"edu":     "教育网",
	"drpeng":  "鹏博士",
	"btvn":    "广电",
	"oversea": "海外",
	"search":  "搜索引擎",
}

func FormatLineInfo(provider ProviderKind, code string) LineInfo {
	if code == "" {
		if provider == ProviderTencent {
			return LineInfo{Code: "默认", Label: "默认"}
		}
		return LineInfo{Code: "default", Label: "默认"}
	}
	if provider == ProviderAliyun {
		if label, ok := aliyunLineLabels[code]; ok {
			return LineInfo{Code: code, Label: label}
		}
	}
	return LineInfo{Code: code, Label: code}
}
