package dns

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type AliyunProvider struct {
	accountID string
	creds     Credentials
	qps       int
	endpoint  string
	client    *http.Client
}

func NewAliyunProvider(accountID string, creds Credentials, qps int) *AliyunProvider {
	if qps <= 0 {
		qps = 5
	}
	return &AliyunProvider{
		accountID: accountID,
		creds:     creds,
		qps:       qps,
		endpoint:  "https://alidns.aliyuncs.com/",
		client:    &http.Client{Timeout: 25 * time.Second},
	}
}

func (p *AliyunProvider) Kind() ProviderKind { return ProviderAliyun }

func (p *AliyunProvider) Capabilities() ProviderCaps {
	return ProviderCaps{
		Batch:          false,
		Remark:         true,
		Weight:         false,
		RecordTypeList: false,
		LineList:       true,
	}
}

func aliyunPercentEncode(s string) string {
	esc := url.QueryEscape(s)
	esc = strings.ReplaceAll(esc, "+", "%20")
	esc = strings.ReplaceAll(esc, "*", "%2A")
	esc = strings.ReplaceAll(esc, "%7E", "~")
	return esc
}

func (p *AliyunProvider) signParams(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, aliyunPercentEncode(k)+"="+aliyunPercentEncode(params[k]))
	}
	canonical := strings.Join(parts, "&")
	stringToSign := "POST&%2F&" + aliyunPercentEncode(canonical)

	mac := hmac.New(sha1.New, []byte(p.creds.AccessKeySecret+"&"))
	mac.Write([]byte(stringToSign))
	sig := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	return canonical + "&Signature=" + aliyunPercentEncode(sig)
}

func randomNonce() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type aliyunErrorResp struct {
	RequestID string `json:"RequestId"`
	Code      string `json:"Code"`
	Message   string `json:"Message"`
}

var (
	reAliThrottle = regexp.MustCompile(`(?i)^Throttling`)
	reAliAuth     = regexp.MustCompile(`(?i)^(InvalidAccessKeyId|SignatureDoesNotMatch|Forbidden|NoPermission|InvalidSecurityToken)`)
	reAliNotFound = regexp.MustCompile(`(?i)(DomainNotExist|DomainRecordNotBelongToUser|InvalidDomainName)`)
	reAliConflict = regexp.MustCompile(`(?i)(Duplicate|RecordExist|Conflict)`)
	reAliQuota    = regexp.MustCompile(`(?i)(Quota|LimitExceeded|CountLimit)`)
	reAliParam    = regexp.MustCompile(`(?i)^Invalid|^Missing`)
)

func normalizeAliyunError(statusCode int, code, message, requestID string) *APIError {
	if code == "" {
		code = "UNKNOWN"
	}
	if message == "" {
		message = "阿里云接口调用失败"
	}
	message = RedactSecrets(message)
	switch {
	case reAliThrottle.MatchString(code):
		return NewProviderError("RATE_LIMITED", "阿里云接口被限流，请稍后重试", code, requestID, true)
	case reAliAuth.MatchString(code):
		return NewProviderError("AUTH_INVALID", "阿里云 AK/SK 无效或权限不足", code, requestID, false)
	case reAliNotFound.MatchString(code):
		return NewProviderError("NOT_FOUND", "域名或记录不存在", code, requestID, false)
	case reAliConflict.MatchString(code):
		return NewProviderError("CONFLICT", "记录已存在或与现有记录冲突", code, requestID, false)
	case reAliQuota.MatchString(code):
		return NewProviderError("QUOTA_EXCEEDED", "超出阿里云套餐配额限制", code, requestID, false)
	case reAliParam.MatchString(code):
		return NewProviderError("INVALID_PARAM", message, code, requestID, false)
	case statusCode >= 500:
		return NewProviderError("NETWORK", "阿里云服务暂时不可用", code, requestID, true)
	default:
		return NewProviderError("UNKNOWN", message, code, requestID, false)
	}
}

func (p *AliyunProvider) call(ctx context.Context, action string, extra map[string]string, out any) (string, error) {
	return runWithRetry(ctx, p.accountID, p.qps, func() (string, error) {
		params := map[string]string{
			"Action":           action,
			"Version":          "2015-01-09",
			"Format":           "JSON",
			"AccessKeyId":      p.creds.AccessKeyID,
			"SignatureMethod":  "HMAC-SHA1",
			"SignatureVersion": "1.0",
			"SignatureNonce":   randomNonce(),
			"Timestamp":        time.Now().UTC().Format("2006-01-02T15:04:05Z"),
		}
		for k, v := range extra {
			if v != "" {
				params[k] = v
			}
		}
		bodyStr := p.signParams(params)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, strings.NewReader(bodyStr))
		if err != nil {
			return "", NewProviderError("NETWORK", "构造阿里云请求失败", "REQ_BUILD", "", false)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")

		resp, err := p.client.Do(req)
		if err != nil {
			return "", NewProviderError("NETWORK", "网络异常，无法连接阿里云接口", "NET_ERR", "", true)
		}
		defer resp.Body.Close()

		raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			return "", NewProviderError("NETWORK", "读取阿里云响应失败", "READ_ERR", "", true)
		}

		var errBody aliyunErrorResp
		_ = json.Unmarshal(raw, &errBody)
		if resp.StatusCode >= 400 || errBody.Code != "" {
			return "", normalizeAliyunError(resp.StatusCode, errBody.Code, errBody.Message, errBody.RequestID)
		}
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				return "", NewProviderError("UNKNOWN", fmt.Sprintf("解析阿里云响应失败: %v", err), "DECODE_ERR", errBody.RequestID, false)
			}
		}
		return errBody.RequestID, nil
	})
}

func (p *AliyunProvider) Verify(ctx context.Context) error {
	_, err := p.call(ctx, "DescribeDomains", map[string]string{
		"PageNumber": "1",
		"PageSize":   "1",
	}, nil)
	return err
}

func (p *AliyunProvider) ListZones(ctx context.Context) ([]RawZone, error) {
	var zones []RawZone
	page := 1
	for {
		var resp struct {
			TotalCount int `json:"TotalCount"`
			Domains    struct {
				Domain []struct {
					DomainName      string `json:"DomainName"`
					DomainID        string `json:"DomainId"`
					RecordCount     int    `json:"RecordCount"`
					VersionName     string `json:"VersionName"`
					InstanceEndTime string `json:"InstanceEndTime"`
					InstanceExpired bool   `json:"InstanceExpired"`
				} `json:"Domain"`
			} `json:"Domains"`
		}
		_, err := p.call(ctx, "DescribeDomains", map[string]string{
			"PageNumber": strconv.Itoa(page),
			"PageSize":   "100",
		}, &resp)
		if err != nil {
			return nil, err
		}
		list := resp.Domains.Domain
		for _, item := range list {
			if item.DomainName == "" {
				continue
			}
			st := "ENABLE"
			if item.InstanceExpired {
				st = "EXPIRED"
			}
			zones = append(zones, RawZone{
				Name:         item.DomainName,
				RemoteZoneID: item.DomainID,
				RecordCount:  item.RecordCount,
				GradeTitle:   item.VersionName,
				VipEndAt:     item.InstanceEndTime,
				Status:       st,
			})
		}
		if len(list) == 0 || len(zones) >= resp.TotalCount {
			break
		}
		page++
	}
	return zones, nil
}

type aliyunRecordItem struct {
	RecordID        string `json:"RecordId"`
	RR              string `json:"RR"`
	Type            string `json:"Type"`
	Value           string `json:"Value"`
	TTL             int    `json:"TTL"`
	Line            string `json:"Line"`
	Priority        *int   `json:"Priority"`
	Weight          *int   `json:"Weight"`
	Status          string `json:"Status"`
	Remark          string `json:"Remark"`
	UpdateTimestamp int64  `json:"UpdateTimestamp"`
}

func mapAliyunRecord(raw aliyunRecordItem) RawRecord {
	name := raw.RR
	if name == "" {
		name = "@"
	}
	ttl := raw.TTL
	if ttl <= 0 {
		ttl = 600
	}
	line := raw.Line
	if line == "" {
		line = "default"
	}
	status := RecordStatusEnable
	if strings.EqualFold(raw.Status, "DISABLE") {
		status = RecordStatusDisable
	}
	var updatedAt string
	if raw.UpdateTimestamp > 0 {
		// Aliyun returns milliseconds or seconds depending on endpoint
		ts := raw.UpdateTimestamp
		if ts > 1e12 {
			updatedAt = time.UnixMilli(ts).UTC().Format(time.RFC3339)
		} else {
			updatedAt = time.Unix(ts, 0).UTC().Format(time.RFC3339)
		}
	}
	return RawRecord{
		RemoteID:        raw.RecordID,
		Name:            name,
		Type:            strings.ToUpper(raw.Type),
		Value:           raw.Value,
		TTL:             ttl,
		Line:            line,
		Priority:        raw.Priority,
		Weight:          raw.Weight,
		Status:          status,
		Remark:          raw.Remark,
		RemoteUpdatedAt: updatedAt,
	}
}

func (p *AliyunProvider) ListRecords(ctx context.Context, zone ZoneRef) ([]RawRecord, error) {
	var records []RawRecord
	page := 1
	for {
		var resp struct {
			TotalCount    int `json:"TotalCount"`
			DomainRecords struct {
				Record []aliyunRecordItem `json:"Record"`
			} `json:"DomainRecords"`
		}
		_, err := p.call(ctx, "DescribeDomainRecords", map[string]string{
			"DomainName": zone.Name,
			"PageNumber": strconv.Itoa(page),
			"PageSize":   "500",
		}, &resp)
		if err != nil {
			return nil, err
		}
		list := resp.DomainRecords.Record
		for _, item := range list {
			records = append(records, mapAliyunRecord(item))
		}
		if len(list) == 0 || len(records) >= resp.TotalCount {
			break
		}
		page++
	}
	return records, nil
}

func (p *AliyunProvider) GetRecord(ctx context.Context, _ ZoneRef, remoteID string) (RawRecord, error) {
	var resp aliyunRecordItem
	_, err := p.call(ctx, "DescribeDomainRecordInfo", map[string]string{
		"RecordId": remoteID,
	}, &resp)
	if err != nil {
		return RawRecord{}, err
	}
	return mapAliyunRecord(resp), nil
}

func (p *AliyunProvider) CreateRecord(ctx context.Context, zone ZoneRef, input RecordInput) (RawRecord, string, error) {
	params := map[string]string{
		"DomainName": zone.Name,
		"RR":         NormalizeRecordName(input.Name),
		"Type":       strings.ToUpper(input.Type),
		"Value":      input.Value,
		"TTL":        strconv.Itoa(input.TTL),
	}
	if input.Line != "" {
		params["Line"] = input.Line
	}
	if strings.EqualFold(input.Type, "MX") && input.Priority != nil {
		params["Priority"] = strconv.Itoa(*input.Priority)
	}
	var resp struct {
		RecordID string `json:"RecordId"`
	}
	reqID, err := p.call(ctx, "AddDomainRecord", params, &resp)
	if err != nil {
		return RawRecord{}, reqID, err
	}
	if resp.RecordID == "" {
		return RawRecord{}, reqID, NewProviderError("UNKNOWN", "阿里云未返回记录 ID", "NoRecordId", reqID, false)
	}
	if input.Remark != nil && *input.Remark != "" {
		_, _ = p.call(ctx, "UpdateDomainRecordRemark", map[string]string{
			"RecordId": resp.RecordID,
			"Remark":   *input.Remark,
		}, nil)
	}
	rec, err := p.GetRecord(ctx, zone, resp.RecordID)
	return rec, reqID, err
}

func (p *AliyunProvider) UpdateRecord(ctx context.Context, zone ZoneRef, remoteID string, input RecordInput) (RawRecord, string, error) {
	params := map[string]string{
		"RecordId": remoteID,
		"RR":       NormalizeRecordName(input.Name),
		"Type":     strings.ToUpper(input.Type),
		"Value":    input.Value,
		"TTL":      strconv.Itoa(input.TTL),
	}
	if input.Line != "" {
		params["Line"] = input.Line
	}
	if strings.EqualFold(input.Type, "MX") && input.Priority != nil {
		params["Priority"] = strconv.Itoa(*input.Priority)
	}
	reqID, err := p.call(ctx, "UpdateDomainRecord", params, nil)
	if err != nil {
		return RawRecord{}, reqID, err
	}
	if input.Remark != nil {
		_, _ = p.call(ctx, "UpdateDomainRecordRemark", map[string]string{
			"RecordId": remoteID,
			"Remark":   *input.Remark,
		}, nil)
	}
	rec, err := p.GetRecord(ctx, zone, remoteID)
	return rec, reqID, err
}

func (p *AliyunProvider) DeleteRecord(ctx context.Context, _ ZoneRef, remoteID string) (string, error) {
	return p.call(ctx, "DeleteDomainRecord", map[string]string{
		"RecordId": remoteID,
	}, nil)
}

func (p *AliyunProvider) SetStatus(ctx context.Context, _ ZoneRef, remoteID string, status RecordStatus) (string, error) {
	return p.call(ctx, "SetDomainRecordStatus", map[string]string{
		"RecordId": remoteID,
		"Status":   string(status),
	}, nil)
}

func (p *AliyunProvider) ListLines(ctx context.Context, zone ZoneRef) ([]LineOption, error) {
	var resp struct {
		RecordLines struct {
			RecordLine []struct {
				LineCode        string `json:"LineCode"`
				LineName        string `json:"LineName"`
				LineDisplayName string `json:"LineDisplayName"`
			} `json:"RecordLine"`
		} `json:"RecordLines"`
	}
	_, err := p.call(ctx, "DescribeDomainInfo", map[string]string{
		"DomainName": zone.Name,
	}, &resp)
	if err != nil {
		return []LineOption{{Code: "default", Label: "默认"}}, nil
	}
	var out []LineOption
	for _, l := range resp.RecordLines.RecordLine {
		if l.LineCode == "" {
			continue
		}
		label := l.LineName
		if label == "" {
			label = FormatLineInfo(ProviderAliyun, l.LineCode).Label
		}
		out = append(out, LineOption{Code: l.LineCode, Label: label})
	}
	if len(out) == 0 {
		return []LineOption{{Code: "default", Label: "默认"}}, nil
	}
	return out, nil
}

func (p *AliyunProvider) ListRecordTypes(_ context.Context, _ ZoneRef) ([]string, error) {
	return []string{"A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV", "CAA", "REDIRECT_URL", "FORWORD_URL"}, nil
}
