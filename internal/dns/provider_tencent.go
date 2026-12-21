package dns

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const tencentDefaultLine = "默认"

type TencentProvider struct {
	accountID string
	creds     Credentials
	qps       int
	host      string
	endpoint  string
	client    *http.Client
}

func NewTencentProvider(accountID string, creds Credentials, qps int) *TencentProvider {
	if qps <= 0 {
		qps = 10
	}
	return &TencentProvider{
		accountID: accountID,
		creds:     creds,
		qps:       qps,
		host:      "dnspod.tencentcloudapi.com",
		endpoint:  "https://dnspod.tencentcloudapi.com/",
		client:    &http.Client{Timeout: 25 * time.Second},
	}
}

func (p *TencentProvider) Kind() ProviderKind { return ProviderTencent }

func (p *TencentProvider) Capabilities() ProviderCaps {
	return ProviderCaps{
		Batch:          true,
		Remark:         true,
		Weight:         true,
		RecordTypeList: true,
		LineList:       true,
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, msg string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(msg))
	return mac.Sum(nil)
}

var (
	reTxThrottle = regexp.MustCompile(`(?i)^RequestLimitExceeded`)
	reTxAuth     = regexp.MustCompile(`(?i)^(AuthFailure|UnauthorizedOperation|InvalidCredential)`)
	reTxNotFound = regexp.MustCompile(`(?i)(DomainNotExist|NoDataOfRecord|ResourceNotFound)`)
	reTxConflict = regexp.MustCompile(`(?i)(Exist|Duplicate|Conflict)`)
	reTxQuota    = regexp.MustCompile(`(?i)(LimitExceeded|Quota|CountLimit|PackageLimit)`)
	reTxParam    = regexp.MustCompile(`(?i)^InvalidParameter`)
	reTxInternal = regexp.MustCompile(`(?i)^InternalError`)
)

func normalizeTencentError(statusCode int, code, message, requestID string) *APIError {
	if code == "" {
		code = "UNKNOWN"
	}
	if message == "" {
		message = "腾讯云接口调用失败"
	}
	message = RedactSecrets(message)
	switch {
	case reTxThrottle.MatchString(code):
		return NewProviderError("RATE_LIMITED", "腾讯云接口被限流，请稍后重试", code, requestID, true)
	case reTxAuth.MatchString(code):
		return NewProviderError("AUTH_INVALID", "腾讯云 AK/SK 无效或权限不足", code, requestID, false)
	case reTxNotFound.MatchString(code):
		return NewProviderError("NOT_FOUND", "域名或记录不存在", code, requestID, false)
	case reTxConflict.MatchString(code):
		return NewProviderError("CONFLICT", "记录已存在或与现有记录冲突", code, requestID, false)
	case reTxQuota.MatchString(code):
		return NewProviderError("QUOTA_EXCEEDED", "超出腾讯云套餐配额限制", code, requestID, false)
	case reTxParam.MatchString(code):
		return NewProviderError("INVALID_PARAM", message, code, requestID, false)
	case reTxInternal.MatchString(code) || statusCode >= 500:
		return NewProviderError("NETWORK", "腾讯云服务暂时不可用", code, requestID, true)
	default:
		return NewProviderError("UNKNOWN", message, code, requestID, false)
	}
}

func (p *TencentProvider) call(ctx context.Context, action string, payload any, out any) (string, error) {
	return runWithRetry(ctx, p.accountID, p.qps, func() (string, error) {
		if payload == nil {
			payload = map[string]any{}
		}
		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			return "", NewProviderError("INVALID_PARAM", "序列化腾讯云请求失败", "MARSHAL_ERR", "", false)
		}

		now := time.Now().UTC()
		ts := strconv.FormatInt(now.Unix(), 10)
		date := now.Format("2006-01-02")
		service := "dnspod"
		contentType := "application/json; charset=utf-8"

		canonicalHeaders := fmt.Sprintf("content-type:%s\nhost:%s\n", contentType, p.host)
		signedHeaders := "content-type;host"
		canonicalRequest := fmt.Sprintf("POST\n/\n\n%s\n%s\n%s", canonicalHeaders, signedHeaders, sha256Hex(bodyBytes))
		credentialScope := fmt.Sprintf("%s/%s/tc3_request", date, service)
		stringToSign := fmt.Sprintf("TC3-HMAC-SHA256\n%s\n%s\n%s", ts, credentialScope, sha256Hex([]byte(canonicalRequest)))

		secretDate := hmacSHA256([]byte("TC3"+p.creds.AccessKeySecret), date)
		secretService := hmacSHA256(secretDate, service)
		secretSigning := hmacSHA256(secretService, "tc3_request")
		signature := hex.EncodeToString(hmacSHA256(secretSigning, stringToSign))
		authorization := fmt.Sprintf(
			"TC3-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
			p.creds.AccessKeyID, credentialScope, signedHeaders, signature,
		)

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return "", NewProviderError("NETWORK", "构造腾讯云请求失败", "REQ_BUILD", "", false)
		}
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Host", p.host)
		req.Header.Set("X-TC-Action", action)
		req.Header.Set("X-TC-Version", "2021-03-23")
		req.Header.Set("X-TC-Timestamp", ts)
		req.Header.Set("Authorization", authorization)

		resp, err := p.client.Do(req)
		if err != nil {
			return "", NewProviderError("NETWORK", "网络异常，无法连接腾讯云接口", "NET_ERR", "", true)
		}
		defer resp.Body.Close()

		raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			return "", NewProviderError("NETWORK", "读取腾讯云响应失败", "READ_ERR", "", true)
		}

		var envelope struct {
			Response json.RawMessage `json:"Response"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return "", NewProviderError("UNKNOWN", fmt.Sprintf("解析腾讯云响应失败: %v", err), "DECODE_ERR", "", false)
		}

		var meta struct {
			RequestID string `json:"RequestId"`
			Error     *struct {
				Code    string `json:"Code"`
				Message string `json:"Message"`
			} `json:"Error"`
		}
		_ = json.Unmarshal(envelope.Response, &meta)
		if resp.StatusCode >= 400 || meta.Error != nil {
			code := "UNKNOWN"
			msg := "腾讯云接口调用失败"
			if meta.Error != nil {
				code = meta.Error.Code
				msg = meta.Error.Message
			}
			return "", normalizeTencentError(resp.StatusCode, code, msg, meta.RequestID)
		}
		if out != nil && len(envelope.Response) > 0 {
			if err := json.Unmarshal(envelope.Response, out); err != nil {
				return "", NewProviderError("UNKNOWN", fmt.Sprintf("解析腾讯云数据失败: %v", err), "DECODE_ERR", meta.RequestID, false)
			}
		}
		return meta.RequestID, nil
	})
}

func (p *TencentProvider) Verify(ctx context.Context) error {
	_, err := p.call(ctx, "DescribeDomainList", map[string]any{
		"Offset": 0,
		"Limit":  1,
	}, nil)
	return err
}

func (p *TencentProvider) ListZones(ctx context.Context) ([]RawZone, error) {
	var zones []RawZone
	offset := 0
	for {
		var resp struct {
			DomainCountInfo struct {
				AllTotal    int `json:"AllTotal"`
				DomainTotal int `json:"DomainTotal"`
			} `json:"DomainCountInfo"`
			DomainList []struct {
				DomainID    uint64 `json:"DomainId"`
				Name        string `json:"Name"`
				RecordCount int    `json:"RecordCount"`
				GradeTitle  string `json:"GradeTitle"`
				VipEndAt    string `json:"VipEndAt"`
				Status      string `json:"Status"`
				TTL         int    `json:"TTL"`
			} `json:"DomainList"`
		}
		_, err := p.call(ctx, "DescribeDomainList", map[string]any{
			"Offset": offset,
			"Limit":  100,
		}, &resp)
		if err != nil {
			return nil, err
		}
		for _, item := range resp.DomainList {
			if item.Name == "" {
				continue
			}
			zones = append(zones, RawZone{
				Name:         item.Name,
				RemoteZoneID: strconv.FormatUint(item.DomainID, 10),
				RecordCount:  item.RecordCount,
				GradeTitle:   item.GradeTitle,
				VipEndAt:     item.VipEndAt,
				Status:       item.Status,
				DefaultTTL:   item.TTL,
			})
		}
		offset += len(resp.DomainList)
		total := resp.DomainCountInfo.AllTotal
		if total == 0 {
			total = resp.DomainCountInfo.DomainTotal
		}
		if len(resp.DomainList) == 0 || offset >= total {
			break
		}
	}
	return zones, nil
}

type tencentRecordItem struct {
	RecordID     uint64 `json:"RecordId"`
	ID           uint64 `json:"Id"`
	Name         string `json:"Name"`
	SubDomain    string `json:"SubDomain"`
	Type         string `json:"Type"`
	RecordType   string `json:"RecordType"`
	Value        string `json:"Value"`
	TTL          int    `json:"TTL"`
	Line         string `json:"Line"`
	RecordLine   string `json:"RecordLine"`
	LineID       string `json:"LineId"`
	RecordLineID string `json:"RecordLineId"`
	MX           *int   `json:"MX"`
	Weight       *int   `json:"Weight"`
	Status       string `json:"Status"`
	Enabled      *int   `json:"Enabled"`
	Remark       string `json:"Remark"`
	UpdatedOn    string `json:"UpdatedOn"`
}

func mapTencentRecord(raw tencentRecordItem) RawRecord {
	id := raw.RecordID
	if id == 0 {
		id = raw.ID
	}
	name := raw.SubDomain
	if name == "" {
		name = raw.Name
	}
	if name == "" {
		name = "@"
	}
	recType := raw.RecordType
	if recType == "" {
		recType = raw.Type
	}
	if recType == "" {
		recType = "A"
	}
	line := raw.RecordLine
	if line == "" {
		line = raw.Line
	}
	if line == "" {
		line = tencentDefaultLine
	}
	lineID := raw.RecordLineID
	if lineID == "" {
		lineID = raw.LineID
	}
	ttl := raw.TTL
	if ttl <= 0 {
		ttl = 600
	}
	enabled := true
	if raw.Status != "" {
		enabled = !strings.EqualFold(raw.Status, "DISABLE")
	} else if raw.Enabled != nil {
		enabled = *raw.Enabled == 1
	}
	status := RecordStatusEnable
	if !enabled {
		status = RecordStatusDisable
	}
	return RawRecord{
		RemoteID:        strconv.FormatUint(id, 10),
		Name:            name,
		Type:            strings.ToUpper(recType),
		Value:           raw.Value,
		TTL:             ttl,
		Line:            line,
		LineID:          lineID,
		Priority:        raw.MX,
		Weight:          raw.Weight,
		Status:          status,
		Remark:          raw.Remark,
		RemoteUpdatedAt: raw.UpdatedOn,
	}
}

func (p *TencentProvider) ListRecords(ctx context.Context, zone ZoneRef) ([]RawRecord, error) {
	var records []RawRecord
	offset := 0
	for {
		var resp struct {
			RecordCountInfo struct {
				TotalCount int `json:"TotalCount"`
			} `json:"RecordCountInfo"`
			RecordList []tencentRecordItem `json:"RecordList"`
		}
		_, err := p.call(ctx, "DescribeRecordList", map[string]any{
			"Domain": zone.Name,
			"Offset": offset,
			"Limit":  500,
		}, &resp)
		if err != nil {
			// Tencent returns ResourceNotFound.NoDataOfRecord when a domain has 0 records
			if apiErr, ok := err.(*APIError); ok && apiErr.Code == "NOT_FOUND" && strings.Contains(apiErr.ProviderCode, "NoDataOfRecord") {
				return records, nil
			}
			return nil, err
		}
		for _, item := range resp.RecordList {
			records = append(records, mapTencentRecord(item))
		}
		offset += len(resp.RecordList)
		if len(resp.RecordList) == 0 || offset >= resp.RecordCountInfo.TotalCount {
			break
		}
	}
	return records, nil
}

func (p *TencentProvider) GetRecord(ctx context.Context, zone ZoneRef, remoteID string) (RawRecord, error) {
	rid, err := strconv.ParseUint(remoteID, 10, 64)
	if err != nil {
		return RawRecord{}, NewAPIError(422, "INVALID_PARAM", "无效的腾讯云记录 ID")
	}
	var resp struct {
		RecordInfo tencentRecordItem `json:"RecordInfo"`
	}
	_, err = p.call(ctx, "DescribeRecord", map[string]any{
		"Domain":   zone.Name,
		"RecordId": rid,
	}, &resp)
	if err != nil {
		return RawRecord{}, err
	}
	return mapTencentRecord(resp.RecordInfo), nil
}

func (p *TencentProvider) CreateRecord(ctx context.Context, zone ZoneRef, input RecordInput) (RawRecord, string, error) {
	line := input.Line
	if line == "" {
		line = tencentDefaultLine
	}
	body := map[string]any{
		"Domain":     zone.Name,
		"SubDomain":  NormalizeRecordName(input.Name),
		"RecordType": strings.ToUpper(input.Type),
		"RecordLine": line,
		"Value":      input.Value,
		"TTL":        input.TTL,
	}
	if input.LineID != "" {
		body["RecordLineId"] = input.LineID
	}
	if strings.EqualFold(input.Type, "MX") && input.Priority != nil {
		body["MX"] = *input.Priority
	}
	if input.Weight != nil {
		body["Weight"] = *input.Weight
	}
	if input.Status != "" {
		body["Status"] = string(input.Status)
	}
	if input.Remark != nil {
		body["Remark"] = *input.Remark
	}
	var resp struct {
		RecordID uint64 `json:"RecordId"`
	}
	reqID, err := p.call(ctx, "CreateRecord", body, &resp)
	if err != nil {
		return RawRecord{}, reqID, err
	}
	if resp.RecordID == 0 {
		return RawRecord{}, reqID, NewProviderError("UNKNOWN", "腾讯云未返回记录 ID", "NoRecordId", reqID, false)
	}
	rec, err := p.GetRecord(ctx, zone, strconv.FormatUint(resp.RecordID, 10))
	return rec, reqID, err
}

func (p *TencentProvider) UpdateRecord(ctx context.Context, zone ZoneRef, remoteID string, input RecordInput) (RawRecord, string, error) {
	rid, err := strconv.ParseUint(remoteID, 10, 64)
	if err != nil {
		return RawRecord{}, "", NewAPIError(422, "INVALID_PARAM", "无效的腾讯云记录 ID")
	}
	line := input.Line
	if line == "" {
		line = tencentDefaultLine
	}
	body := map[string]any{
		"Domain":     zone.Name,
		"RecordId":   rid,
		"SubDomain":  NormalizeRecordName(input.Name),
		"RecordType": strings.ToUpper(input.Type),
		"RecordLine": line,
		"Value":      input.Value,
		"TTL":        input.TTL,
	}
	if input.LineID != "" {
		body["RecordLineId"] = input.LineID
	}
	if strings.EqualFold(input.Type, "MX") && input.Priority != nil {
		body["MX"] = *input.Priority
	}
	if input.Weight != nil {
		body["Weight"] = *input.Weight
	}
	if input.Status != "" {
		body["Status"] = string(input.Status)
	}
	if input.Remark != nil {
		body["Remark"] = *input.Remark
	}
	reqID, err := p.call(ctx, "ModifyRecord", body, nil)
	if err != nil {
		return RawRecord{}, reqID, err
	}
	rec, err := p.GetRecord(ctx, zone, remoteID)
	return rec, reqID, err
}

func (p *TencentProvider) DeleteRecord(ctx context.Context, zone ZoneRef, remoteID string) (string, error) {
	rid, err := strconv.ParseUint(remoteID, 10, 64)
	if err != nil {
		return "", NewAPIError(422, "INVALID_PARAM", "无效的腾讯云记录 ID")
	}
	return p.call(ctx, "DeleteRecord", map[string]any{
		"Domain":   zone.Name,
		"RecordId": rid,
	}, nil)
}

func (p *TencentProvider) SetStatus(ctx context.Context, zone ZoneRef, remoteID string, status RecordStatus) (string, error) {
	rid, err := strconv.ParseUint(remoteID, 10, 64)
	if err != nil {
		return "", NewAPIError(422, "INVALID_PARAM", "无效的腾讯云记录 ID")
	}
	return p.call(ctx, "ModifyRecordStatus", map[string]any{
		"Domain":   zone.Name,
		"RecordId": rid,
		"Status":   string(status),
	}, nil)
}

func (p *TencentProvider) ListLines(ctx context.Context, zone ZoneRef) ([]LineOption, error) {
	var resp struct {
		LineList []struct {
			Name   string `json:"Name"`
			LineID string `json:"LineId"`
		} `json:"LineList"`
	}
	_, err := p.call(ctx, "DescribeRecordLineList", map[string]any{
		"Domain":      zone.Name,
		"DomainGrade": "DP_FREE",
	}, &resp)
	if err == nil && len(resp.LineList) > 0 {
		out := make([]LineOption, 0, len(resp.LineList))
		for _, l := range resp.LineList {
			if l.Name != "" {
				out = append(out, LineOption{Code: l.Name, Label: l.Name, ID: l.LineID})
			}
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	return []LineOption{{Code: tencentDefaultLine, Label: tencentDefaultLine}}, nil
}

func (p *TencentProvider) ListRecordTypes(ctx context.Context, _ ZoneRef) ([]string, error) {
	var resp struct {
		TypeList []string `json:"TypeList"`
	}
	_, err := p.call(ctx, "DescribeRecordType", map[string]any{
		"DomainGrade": "DP_FREE",
	}, &resp)
	if err == nil && len(resp.TypeList) > 0 {
		return resp.TypeList, nil
	}
	return []string{"A", "AAAA", "CNAME", "MX", "TXT", "NS", "SRV", "CAA"}, nil
}
