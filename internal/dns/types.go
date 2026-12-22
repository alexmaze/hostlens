package dns

import "fmt"

type ProviderKind string

const (
	ProviderAliyun  ProviderKind = "aliyun"
	ProviderTencent ProviderKind = "tencent"
)

type RecordStatus string

const (
	RecordStatusEnable  RecordStatus = "ENABLE"
	RecordStatusDisable RecordStatus = "DISABLE"
)

type DriftState string

const (
	DriftNone         DriftState = "NONE"
	DriftValueChanged DriftState = "VALUE_CHANGED"
	DriftRecordGone   DriftState = "RECORD_GONE"
)

type HostSource string

const (
	HostSourceNode   HostSource = "node"
	HostSourceCustom HostSource = "custom"
)

type SealedSecret struct {
	Cipher     string `json:"cipher"`
	IV         string `json:"iv"`
	Tag        string `json:"tag"`
	KeyVersion int    `json:"key_version"`
}

type AccountRecord struct {
	ID             string       `json:"id"`
	Provider       ProviderKind `json:"provider"`
	Name           string       `json:"name"`
	AccessKeyID    string       `json:"access_key_id"`
	Secret         SealedSecret `json:"secret"`
	Readonly       bool         `json:"readonly"`
	Status         string       `json:"status"` // unverified | ok | invalid
	LastVerifiedAt string       `json:"last_verified_at,omitempty"`
	LastError      string       `json:"last_error,omitempty"`
	CreatedAt      string       `json:"created_at"`
	UpdatedAt      string       `json:"updated_at"`
}

type AccountSummary struct {
	ID              string       `json:"id"`
	Provider        ProviderKind `json:"provider"`
	Name            string       `json:"name"`
	AccessKeyMasked string       `json:"accessKeyMasked"`
	Readonly        bool         `json:"readonly"`
	Status          string       `json:"status"`
	LastVerifiedAt  string       `json:"lastVerifiedAt,omitempty"`
	LastError       string       `json:"lastError,omitempty"`
	ZoneCount       int          `json:"zoneCount"`
}

type ZoneRecord struct {
	ID           string       `json:"id"`
	AccountID    string       `json:"account_id"`
	Provider     ProviderKind `json:"provider"`
	Name         string       `json:"name"`
	RemoteZoneID string       `json:"remote_zone_id,omitempty"`
	RecordCount  int          `json:"record_count"`
	GradeTitle   string       `json:"grade_title,omitempty"`
	VipEndAt     string       `json:"vip_end_at,omitempty"`
	Status       string       `json:"status,omitempty"`
	DefaultTTL   int          `json:"default_ttl,omitempty"`
	LastSyncedAt string       `json:"last_synced_at,omitempty"`
}

type ZoneSummary struct {
	ID           string       `json:"id"`
	AccountID    string       `json:"accountId"`
	AccountName  string       `json:"accountName"`
	Provider     ProviderKind `json:"provider"`
	Name         string       `json:"name"`
	RecordCount  int          `json:"recordCount"`
	GradeTitle   string       `json:"gradeTitle,omitempty"`
	VipEndAt     string       `json:"vipEndAt,omitempty"`
	Status       string       `json:"status,omitempty"`
	DefaultTTL   int          `json:"defaultTtl,omitempty"`
	LastSyncedAt string       `json:"lastSyncedAt,omitempty"`
}

type LineInfo struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

type LineOption struct {
	Code  string `json:"code"`
	Label string `json:"label"`
	ID    string `json:"id,omitempty"`
}

type CachedRecord struct {
	ID              string       `json:"id"`
	ZoneID          string       `json:"zone_id"`
	Provider        ProviderKind `json:"provider"`
	RemoteRecordID  string       `json:"remote_record_id"`
	Name            string       `json:"name"`
	Type            string       `json:"type"`
	Value           string       `json:"value"`
	TTL             int          `json:"ttl"`
	Line            string       `json:"line,omitempty"`
	LineID          string       `json:"line_id,omitempty"`
	Priority        *int         `json:"priority,omitempty"`
	Weight          *int         `json:"weight,omitempty"`
	Status          RecordStatus `json:"status"`
	Remark          string       `json:"remark,omitempty"`
	RemoteUpdatedAt string       `json:"remote_updated_at,omitempty"`
	SyncedAt        string       `json:"synced_at"`
}

type HostLinkInfo struct {
	AddressID  string     `json:"addressId"`
	HostID     string     `json:"hostId"`
	HostName   string     `json:"hostName"`
	HostSource HostSource `json:"hostSource"`
	IP         string     `json:"ip"`
	Drift      DriftState `json:"drift"`
}

type NormalizedRecord struct {
	ID              string        `json:"id"`
	ZoneID          string        `json:"zoneId"`
	RemoteID        string        `json:"remoteId"`
	Name            string        `json:"name"`
	FQDN            string        `json:"fqdn"`
	Type            string        `json:"type"`
	Value           string        `json:"value"`
	TTL             int           `json:"ttl"`
	Line            LineInfo      `json:"line"`
	LineID          string        `json:"lineId,omitempty"`
	Priority        *int          `json:"priority,omitempty"`
	Weight          *int          `json:"weight,omitempty"`
	Status          RecordStatus  `json:"status"`
	Remark          string        `json:"remark,omitempty"`
	RemoteUpdatedAt string        `json:"remoteUpdatedAt,omitempty"`
	Host            *HostLinkInfo `json:"host,omitempty"`
}

type RecordInput struct {
	Name          string       `json:"name"`
	Type          string       `json:"type"`
	Value         string       `json:"value"`
	TTL           int          `json:"ttl"`
	Line          string       `json:"line,omitempty"`
	LineID        string       `json:"lineId,omitempty"`
	Priority      *int         `json:"priority,omitempty"`
	Weight        *int         `json:"weight,omitempty"`
	Status        RecordStatus `json:"status,omitempty"`
	Remark        *string      `json:"remark,omitempty"`
	HostAddressID *string      `json:"hostAddressId,omitempty"`
	UnbindHost    bool         `json:"unbindHost,omitempty"`
}

type RawZone struct {
	Name         string
	RemoteZoneID string
	RecordCount  int
	GradeTitle   string
	VipEndAt     string
	Status       string
	DefaultTTL   int
}

type RawRecord struct {
	RemoteID        string
	Name            string
	Type            string
	Value           string
	TTL             int
	Line            string
	LineID          string
	Priority        *int
	Weight          *int
	Status          RecordStatus
	Remark          string
	RemoteUpdatedAt string
}

type HostAddress struct {
	ID            string `json:"id"`
	IP            string `json:"ip"`
	Version       int    `json:"version"`       // 4 or 6
	Scope         string `json:"scope"`         // PUBLIC | PRIVATE
	IsPrimary     bool   `json:"isPrimary"`     // primary address
	AutoCollected bool   `json:"autoCollected"` // true if auto-derived from HostLens Node snapshot
}

type CustomHost struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Remark    string        `json:"remark,omitempty"`
	Tags      []string      `json:"tags"`
	Status    string        `json:"status"` // ACTIVE | INACTIVE
	Addresses []HostAddress `json:"addresses"`
	CreatedAt string        `json:"createdAt"`
	UpdatedAt string        `json:"updatedAt"`
}

type UnifiedHost struct {
	ID          string        `json:"id"`
	Source      HostSource    `json:"source"` // "node" | "custom"
	NodeID      string        `json:"nodeId,omitempty"`
	Name        string        `json:"name"`
	Group       string        `json:"group,omitempty"`
	Online      *bool         `json:"online,omitempty"`
	Remark      string        `json:"remark,omitempty"`
	Tags        []string      `json:"tags"`
	Status      string        `json:"status"` // ACTIVE | INACTIVE
	Addresses   []HostAddress `json:"addresses"`
	RecordCount int           `json:"recordCount"`
	DriftCount  int           `json:"driftCount"`
	CreatedAt   string        `json:"createdAt,omitempty"`
	UpdatedAt   string        `json:"updatedAt,omitempty"`
}

type RecordHostLink struct {
	ID             string     `json:"id"`
	ZoneID         string     `json:"zoneId"`
	RemoteRecordID string     `json:"remoteRecordId"`
	HostSource     HostSource `json:"hostSource"` // "node" | "custom"
	HostID         string     `json:"hostId"`
	HostAddressID  string     `json:"hostAddressId"`
	Drift          DriftState `json:"drift"`
	CreatedAt      string     `json:"createdAt"`
	CheckedAt      string     `json:"checkedAt"`
}

type HostUsageRow struct {
	ZoneID      string       `json:"zoneId"`
	ZoneName    string       `json:"zoneName"`
	AccountID   string       `json:"accountId"`
	AccountName string       `json:"accountName"`
	Provider    ProviderKind `json:"provider"`
	RecordID    string       `json:"recordId"`
	RemoteID    string       `json:"remoteId"`
	Name        string       `json:"name"`
	FQDN        string       `json:"fqdn"`
	Type        string       `json:"type"`
	Value       string       `json:"value"`
	Line        string       `json:"line"`
	Status      RecordStatus `json:"status"`
	Drift       DriftState   `json:"drift"`
	AddressID   string       `json:"addressId"`
	SyncedAt    string       `json:"syncedAt,omitempty"`
}

type AuditEntry struct {
	ID           string `json:"id"`
	AccountID    string `json:"accountId,omitempty"`
	ZoneID       string `json:"zoneId,omitempty"`
	ZoneName     string `json:"zoneName"`
	Action       string `json:"action"`
	Before       any    `json:"before,omitempty"`
	After        any    `json:"after,omitempty"`
	Result       string `json:"result"` // ok | failed
	ErrorCode    string `json:"errorCode,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
	RequestID    string `json:"requestId,omitempty"`
	CreatedAt    string `json:"createdAt"`
}

type HttpsCheckState string

const (
	HttpsStateOK           HttpsCheckState = "OK"
	HttpsStateHTTPError    HttpsCheckState = "HTTP_ERROR"
	HttpsStateDNSError     HttpsCheckState = "DNS_ERROR"
	HttpsStateTLSError     HttpsCheckState = "TLS_ERROR"
	HttpsStateTimeout      HttpsCheckState = "TIMEOUT"
	HttpsStateNetworkError HttpsCheckState = "NETWORK_ERROR"
	HttpsStateInvalid      HttpsCheckState = "INVALID"
)

type HttpsCheckResult struct {
	Domain     string          `json:"domain"`
	State      HttpsCheckState `json:"state"`
	OK         bool            `json:"ok"`
	HTTPStatus int             `json:"httpStatus,omitempty"`
	FinalURL   string          `json:"finalUrl,omitempty"`
	Error      string          `json:"error,omitempty"`
	ElapsedMs  int64           `json:"elapsedMs"`
	CheckedAt  string          `json:"checkedAt"`
}

type HostLookupHit struct {
	HostID     string     `json:"hostId"`
	HostName   string     `json:"hostName"`
	HostSource HostSource `json:"hostSource"`
	AddressID  string     `json:"addressId"`
	IP         string     `json:"ip"`
	Scope      string     `json:"scope"`
}

type HostMatchItem struct {
	ZoneID      string          `json:"zoneId"`
	ZoneName    string          `json:"zoneName"`
	AccountName string          `json:"accountName"`
	Provider    ProviderKind    `json:"provider"`
	RemoteID    string          `json:"remoteId"`
	Name        string          `json:"name"`
	FQDN        string          `json:"fqdn"`
	Type        string          `json:"type"`
	Value       string          `json:"value"`
	Line        string          `json:"line"`
	Candidates  []HostLookupHit `json:"candidates"`
	Ambiguous   bool            `json:"ambiguous"`
}

type RolloutPlanItem struct {
	ZoneID      string       `json:"zoneId"`
	ZoneName    string       `json:"zoneName"`
	AccountID   string       `json:"accountId"`
	AccountName string       `json:"accountName"`
	Provider    ProviderKind `json:"provider"`
	RemoteID    string       `json:"remoteId"`
	FQDN        string       `json:"fqdn"`
	Type        string       `json:"type"`
	Line        string       `json:"line"`
	CurrentIP   string       `json:"currentIp"`
	NewIP       string       `json:"newIp"`
	Readonly    bool         `json:"readonly"`
	Drift       DriftState   `json:"drift"`
}

type RolloutPlan struct {
	HostID        string            `json:"hostId"`
	HostName      string            `json:"hostName"`
	HostSource    HostSource        `json:"hostSource"`
	AddressID     string            `json:"addressId"`
	OldIP         string            `json:"oldIp"`
	NewIP         string            `json:"newIp"`
	Version       int               `json:"version"`
	AffectedCount int               `json:"affectedCount"`
	HasReadonly   bool              `json:"hasReadonly"`
	Items         []RolloutPlanItem `json:"items"`
}

type RolloutItemResult struct {
	ZoneID       string `json:"zoneId"`
	ZoneName     string `json:"zoneName"`
	RemoteID     string `json:"remoteId"`
	FQDN         string `json:"fqdn"`
	OK           bool   `json:"ok"`
	ErrorCode    string `json:"errorCode,omitempty"`
	ProviderCode string `json:"providerCode,omitempty"`
	ErrorMessage string `json:"errorMessage,omitempty"`
	RequestID    string `json:"requestId,omitempty"`
}

type RolloutResult struct {
	HostUpdated bool                `json:"hostUpdated"`
	OldIP       string              `json:"oldIp"`
	NewIP       string              `json:"newIp"`
	Succeeded   int                 `json:"succeeded"`
	Failed      int                 `json:"failed"`
	Results     []RolloutItemResult `json:"results"`
}

type ZoneRecordsResponse struct {
	Zone         ZoneSummary        `json:"zone"`
	Readonly     bool               `json:"readonly"`
	GlobalRO     bool               `json:"globalReadonly"`
	Cached       bool               `json:"cached"`
	SyncedAt     string             `json:"syncedAt,omitempty"`
	Records      []NormalizedRecord `json:"records"`
	DriftCount   int                `json:"driftCount"`
	BoundCount   int                `json:"boundCount"`
	Capabilities ProviderCaps       `json:"capabilities"`
}

type ProviderCaps struct {
	Batch          bool `json:"batch"`
	Remark         bool `json:"remark"`
	Weight         bool `json:"weight"`
	RecordTypeList bool `json:"recordTypeList"`
	LineList       bool `json:"lineList"`
}

type SearchResult struct {
	Zones   []ZoneSummary      `json:"zones"`
	Records []NormalizedRecord `json:"records"`
	Hosts   []UnifiedHost      `json:"hosts"`
}

type DomainResolutionInfo struct {
	Domain    string       `json:"domain"`
	ZoneID    string       `json:"zoneId"`
	ZoneName  string       `json:"zoneName"`
	Provider  ProviderKind `json:"provider"`
	Records   []string     `json:"records"` // e.g. "A -> 1.2.3.4", "CNAME -> foo.bar"
	HasDrift  bool         `json:"hasDrift"`
	AllActive bool         `json:"allActive"`
}

type CnameTargetOption struct {
	FQDN     string   `json:"fqdn"`
	ZoneID   string   `json:"zoneId"`
	ZoneName string   `json:"zoneName"`
	Types    []string `json:"types"`
	Summary  string   `json:"summary"`
}

type APIError struct {
	HTTPStatus   int    `json:"-"`
	Code         string `json:"code"`
	Message      string `json:"message"`
	ProviderCode string `json:"providerCode,omitempty"`
	RequestID    string `json:"requestId,omitempty"`
	Retryable    bool   `json:"retryable,omitempty"`
	Details      any    `json:"details,omitempty"`
}

func (e *APIError) Error() string {
	if e.ProviderCode != "" {
		return fmt.Sprintf("%s (%s): %s", e.Code, e.ProviderCode, e.Message)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func NewAPIError(status int, code, msg string) *APIError {
	return &APIError{HTTPStatus: status, Code: code, Message: msg}
}

func NewProviderError(code, msg, providerCode, requestID string, retryable bool) *APIError {
	status := 502
	switch code {
	case "AUTH_INVALID":
		// Use 400 (not 401) so cloud AK/SK errors don't trigger HostLens session logout
		status = 400
	case "NOT_FOUND":
		status = 404
	case "CONFLICT":
		status = 409
	case "INVALID_PARAM":
		status = 422
	case "RATE_LIMITED":
		status = 429
	case "QUOTA_EXCEEDED":
		status = 400
	case "NETWORK":
		status = 503
	}
	return &APIError{
		HTTPStatus:   status,
		Code:         code,
		Message:      msg,
		ProviderCode: providerCode,
		RequestID:    requestID,
		Retryable:    retryable,
	}
}
