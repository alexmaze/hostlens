package dns

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"hostlens/internal/config"
	"hostlens/internal/node"
)

type NodeProviderFunc func() []node.NodeView

type Service struct {
	store        *Store
	box          *SecretBox
	cfg          config.DNSConfig
	nodeProvider NodeProviderFunc
	// Optional factory override for unit tests
	providerFactory func(acc AccountRecord, creds Credentials) (Provider, error)
}

func NewService(dataDir string, cfg config.DNSConfig, nodeProvider NodeProviderFunc) (*Service, error) {
	store, err := NewStore(dataDir)
	if err != nil {
		return nil, err
	}
	box, err := LoadSecretBox(cfg.MasterKey, store.Dir())
	if err != nil {
		return nil, err
	}
	return &Service{
		store:        store,
		box:          box,
		cfg:          cfg,
		nodeProvider: nodeProvider,
	}, nil
}

func (s *Service) Store() *Store { return s.store }

func (s *Service) GlobalReadonly() bool { return s.cfg.Readonly }

func (s *Service) makeProvider(acc AccountRecord) (Provider, error) {
	aad := acc.ID + ":" + acc.AccessKeyID
	secret, err := s.box.Decrypt(acc.Secret, aad)
	if err != nil {
		return nil, NewAPIError(500, "SECRET_DECRYPT_FAILED", "解密云账号密钥失败，请检查 master.key 是否一致")
	}
	creds := Credentials{
		AccessKeyID:     acc.AccessKeyID,
		AccessKeySecret: secret,
	}
	if s.providerFactory != nil {
		return s.providerFactory(acc, creds)
	}
	switch acc.Provider {
	case ProviderAliyun:
		return NewAliyunProvider(acc.ID, creds, s.cfg.EffectiveAliyunQPS()), nil
	case ProviderTencent:
		return NewTencentProvider(acc.ID, creds, s.cfg.EffectiveTencentQPS()), nil
	default:
		return nil, NewAPIError(400, "UNSUPPORTED_PROVIDER", fmt.Sprintf("不支持的云厂商: %s", acc.Provider))
	}
}

func (s *Service) assertWritable(acc AccountRecord) error {
	if s.cfg.Readonly {
		return NewAPIError(403, "READONLY_MODE", "当前 DNS 模块处于全局只读模式（config.yaml dns.readonly=true）")
	}
	if acc.Readonly {
		return NewAPIError(403, "ACCOUNT_READONLY", fmt.Sprintf("云账号「%s」已标记为只读，禁止写入", acc.Name))
	}
	return nil
}

// --- Accounts ---

func (s *Service) ListAccounts() []AccountSummary {
	accounts := s.store.ListAccounts()
	zones := s.store.ListZones("")
	zoneCount := make(map[string]int)
	for _, z := range zones {
		zoneCount[z.AccountID]++
	}
	out := make([]AccountSummary, 0, len(accounts))
	for _, a := range accounts {
		out = append(out, AccountSummary{
			ID:              a.ID,
			Provider:        a.Provider,
			Name:            a.Name,
			AccessKeyMasked: MaskAccessKey(a.AccessKeyID),
			Readonly:        a.Readonly,
			Status:          a.Status,
			LastVerifiedAt:  a.LastVerifiedAt,
			LastError:       a.LastError,
			ZoneCount:       zoneCount[a.ID],
		})
	}
	return out
}

type CreateAccountInput struct {
	Provider        ProviderKind `json:"provider"`
	Name            string       `json:"name"`
	AccessKeyID     string       `json:"accessKeyId"`
	AccessKeySecret string       `json:"accessKeySecret"`
	Readonly        bool         `json:"readonly"`
	SkipVerify      bool         `json:"skipVerify,omitempty"`
}

func (s *Service) CreateAccount(ctx context.Context, in CreateAccountInput) (AccountSummary, error) {
	if in.Provider != ProviderAliyun && in.Provider != ProviderTencent {
		return AccountSummary{}, NewAPIError(422, "VALIDATION_ERROR", "云厂商必须是 aliyun 或 tencent")
	}
	in.Name = strings.TrimSpace(in.Name)
	in.AccessKeyID = strings.TrimSpace(in.AccessKeyID)
	in.AccessKeySecret = strings.TrimSpace(in.AccessKeySecret)
	if in.Name == "" || in.AccessKeyID == "" || in.AccessKeySecret == "" {
		return AccountSummary{}, NewAPIError(422, "VALIDATION_ERROR", "账号名称、AccessKey ID 和 Secret 均不能为空")
	}
	if s.store.AccountNameExists(in.Provider, in.Name, "") {
		return AccountSummary{}, NewAPIError(409, "CONFLICT", "同厂商下已存在同名账号")
	}

	now := time.Now().UTC().Format(time.RFC3339)
	id := NewID("acc")
	sealed, err := s.box.Encrypt(in.AccessKeySecret, id+":"+in.AccessKeyID)
	if err != nil {
		return AccountSummary{}, NewAPIError(500, "ENCRYPT_FAILED", "加密密钥失败")
	}

	acc := AccountRecord{
		ID:          id,
		Provider:    in.Provider,
		Name:        in.Name,
		AccessKeyID: in.AccessKeyID,
		Secret:      sealed,
		Readonly:    in.Readonly,
		Status:      "unverified",
		CreatedAt:   now,
		UpdatedAt:   now,
	}

	if !in.SkipVerify {
		prov, err := s.makeProvider(acc)
		if err != nil {
			return AccountSummary{}, err
		}
		if err := prov.Verify(ctx); err != nil {
			return AccountSummary{}, err
		}
		acc.Status = "ok"
		acc.LastVerifiedAt = now
		acc.LastError = ""
	}

	if err := s.store.PutAccount(acc); err != nil {
		return AccountSummary{}, NewAPIError(500, "STORE_ERROR", err.Error())
	}

	// Best-effort initial zone sync
	if !in.SkipVerify {
		_, _ = s.SyncAccountZones(ctx, acc.ID)
	}

	zones := s.store.ListZones(acc.ID)
	return AccountSummary{
		ID:              acc.ID,
		Provider:        acc.Provider,
		Name:            acc.Name,
		AccessKeyMasked: MaskAccessKey(acc.AccessKeyID),
		Readonly:        acc.Readonly,
		Status:          acc.Status,
		LastVerifiedAt:  acc.LastVerifiedAt,
		LastError:       acc.LastError,
		ZoneCount:       len(zones),
	}, nil
}

type PatchAccountInput struct {
	Name            *string `json:"name,omitempty"`
	Readonly        *bool   `json:"readonly,omitempty"`
	AccessKeyID     *string `json:"accessKeyId,omitempty"`
	AccessKeySecret *string `json:"accessKeySecret,omitempty"`
}

func (s *Service) PatchAccount(ctx context.Context, id string, in PatchAccountInput) (AccountSummary, error) {
	acc, ok := s.store.GetAccount(id)
	if !ok {
		return AccountSummary{}, NewAPIError(404, "NOT_FOUND", "云账号不存在")
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return AccountSummary{}, NewAPIError(422, "VALIDATION_ERROR", "账号名称不能为空")
		}
		if s.store.AccountNameExists(acc.Provider, name, acc.ID) {
			return AccountSummary{}, NewAPIError(409, "CONFLICT", "同厂商下已存在同名账号")
		}
		acc.Name = name
	}
	if in.Readonly != nil {
		acc.Readonly = *in.Readonly
	}
	rotated := false
	if in.AccessKeyID != nil || in.AccessKeySecret != nil {
		ak := acc.AccessKeyID
		if in.AccessKeyID != nil && strings.TrimSpace(*in.AccessKeyID) != "" {
			ak = strings.TrimSpace(*in.AccessKeyID)
		}
		sk := ""
		if in.AccessKeySecret != nil && strings.TrimSpace(*in.AccessKeySecret) != "" {
			sk = strings.TrimSpace(*in.AccessKeySecret)
		} else {
			var err error
			sk, err = s.box.Decrypt(acc.Secret, acc.ID+":"+acc.AccessKeyID)
			if err != nil {
				return AccountSummary{}, NewAPIError(422, "VALIDATION_ERROR", "更换 AccessKey ID 时请一并提供 Secret")
			}
		}
		sealed, err := s.box.Encrypt(sk, acc.ID+":"+ak)
		if err != nil {
			return AccountSummary{}, NewAPIError(500, "ENCRYPT_FAILED", "加密密钥失败")
		}
		acc.AccessKeyID = ak
		acc.Secret = sealed
		rotated = true
	}

	now := time.Now().UTC().Format(time.RFC3339)
	acc.UpdatedAt = now
	if rotated {
		prov, err := s.makeProvider(acc)
		if err != nil {
			return AccountSummary{}, err
		}
		if err := prov.Verify(ctx); err != nil {
			return AccountSummary{}, err
		}
		acc.Status = "ok"
		acc.LastVerifiedAt = now
		acc.LastError = ""
	}
	if err := s.store.PutAccount(acc); err != nil {
		return AccountSummary{}, NewAPIError(500, "STORE_ERROR", err.Error())
	}
	zones := s.store.ListZones(acc.ID)
	return AccountSummary{
		ID:              acc.ID,
		Provider:        acc.Provider,
		Name:            acc.Name,
		AccessKeyMasked: MaskAccessKey(acc.AccessKeyID),
		Readonly:        acc.Readonly,
		Status:          acc.Status,
		LastVerifiedAt:  acc.LastVerifiedAt,
		LastError:       acc.LastError,
		ZoneCount:       len(zones),
	}, nil
}

func (s *Service) VerifyAccount(ctx context.Context, id string) (AccountSummary, error) {
	acc, ok := s.store.GetAccount(id)
	if !ok {
		return AccountSummary{}, NewAPIError(404, "NOT_FOUND", "云账号不存在")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	prov, err := s.makeProvider(acc)
	if err != nil {
		return AccountSummary{}, err
	}
	if err := prov.Verify(ctx); err != nil {
		acc.Status = "invalid"
		acc.LastVerifiedAt = now
		acc.LastError = RedactSecrets(err.Error())
		acc.UpdatedAt = now
		_ = s.store.PutAccount(acc)
		return AccountSummary{}, err
	}
	acc.Status = "ok"
	acc.LastVerifiedAt = now
	acc.LastError = ""
	acc.UpdatedAt = now
	if err := s.store.PutAccount(acc); err != nil {
		return AccountSummary{}, NewAPIError(500, "STORE_ERROR", err.Error())
	}
	zones := s.store.ListZones(acc.ID)
	return AccountSummary{
		ID:              acc.ID,
		Provider:        acc.Provider,
		Name:            acc.Name,
		AccessKeyMasked: MaskAccessKey(acc.AccessKeyID),
		Readonly:        acc.Readonly,
		Status:          acc.Status,
		LastVerifiedAt:  acc.LastVerifiedAt,
		LastError:       acc.LastError,
		ZoneCount:       len(zones),
	}, nil
}

func (s *Service) DeleteAccount(id string) (int, error) {
	if _, ok := s.store.GetAccount(id); !ok {
		return 0, NewAPIError(404, "NOT_FOUND", "云账号不存在")
	}
	removed, err := s.store.DeleteAccount(id)
	if err != nil {
		return 0, NewAPIError(500, "STORE_ERROR", err.Error())
	}
	return removed, nil
}

// --- Zones ---

func (s *Service) ListZones(accountID string) []ZoneSummary {
	accounts := s.store.ListAccounts()
	accName := make(map[string]string, len(accounts))
	for _, a := range accounts {
		accName[a.ID] = a.Name
	}
	zones := s.store.ListZones(accountID)
	out := make([]ZoneSummary, 0, len(zones))
	for _, z := range zones {
		out = append(out, ZoneSummary{
			ID:           z.ID,
			AccountID:    z.AccountID,
			AccountName:  accName[z.AccountID],
			Provider:     z.Provider,
			Name:         z.Name,
			RecordCount:  z.RecordCount,
			GradeTitle:   z.GradeTitle,
			VipEndAt:     z.VipEndAt,
			Status:       z.Status,
			DefaultTTL:   z.DefaultTTL,
			LastSyncedAt: z.LastSyncedAt,
		})
	}
	return out
}

type SyncZonesResult struct {
	SyncedAccounts int               `json:"syncedAccounts"`
	TotalZones     int               `json:"totalZones"`
	Errors         map[string]string `json:"errors,omitempty"`
}

func (s *Service) SyncAccountZones(ctx context.Context, accountID string) (int, error) {
	acc, ok := s.store.GetAccount(accountID)
	if !ok {
		return 0, NewAPIError(404, "NOT_FOUND", "云账号不存在")
	}
	prov, err := s.makeProvider(acc)
	if err != nil {
		return 0, err
	}
	rawZones, err := prov.ListZones(ctx)
	now := time.Now().UTC().Format(time.RFC3339)
	if err != nil {
		acc.Status = "invalid"
		acc.LastError = RedactSecrets(err.Error())
		acc.UpdatedAt = now
		_ = s.store.PutAccount(acc)
		return 0, err
	}
	acc.Status = "ok"
	acc.LastVerifiedAt = now
	acc.LastError = ""
	acc.UpdatedAt = now
	_ = s.store.PutAccount(acc)

	zones, err := s.store.UpsertZonesForAccount(acc.ID, acc.Provider, rawZones, now)
	if err != nil {
		return 0, NewAPIError(500, "STORE_ERROR", err.Error())
	}
	return len(zones), nil
}

func (s *Service) SyncAllZones(ctx context.Context) SyncZonesResult {
	accounts := s.store.ListAccounts()
	res := SyncZonesResult{Errors: make(map[string]string)}
	for _, acc := range accounts {
		n, err := s.SyncAccountZones(ctx, acc.ID)
		if err != nil {
			res.Errors[acc.Name] = RedactSecrets(err.Error())
			continue
		}
		res.SyncedAccounts++
		res.TotalZones += n
	}
	if len(res.Errors) == 0 {
		res.Errors = nil
	}
	return res
}

// --- Unified Hosts (HostLens Nodes + Custom External Hosts) ---

type addressOwner struct {
	HostID     string
	HostName   string
	HostSource HostSource
	Address    HostAddress
}

func (s *Service) buildUnifiedHosts() ([]UnifiedHost, map[string]addressOwner) {
	var hosts []UnifiedHost
	addrMap := make(map[string]addressOwner)

	// 1. HostLens Nodes
	if s.nodeProvider != nil {
		nodes := s.nodeProvider()
		for _, n := range nodes {
			hostID := "node:" + n.ID
			var addrs []HostAddress
			seenIP := make(map[string]bool)

			if n.Host != nil && strings.TrimSpace(n.Host.PublicIP) != "" {
				if norm, ver, ok := NormalizeIP(n.Host.PublicIP); ok {
					seenIP[norm] = true
					a := HostAddress{
						ID:            "nodeaddr:" + n.ID + ":public",
						IP:            norm,
						Version:       ver,
						Scope:         "PUBLIC",
						IsPrimary:     true,
						AutoCollected: true,
					}
					addrs = append(addrs, a)
					addrMap[a.ID] = addressOwner{HostID: hostID, HostName: n.Name, HostSource: HostSourceNode, Address: a}
				}
			}
			if n.Host != nil {
				for _, lip := range n.Host.LocalIPs {
					if norm, ver, ok := NormalizeIP(lip); ok && !seenIP[norm] {
						seenIP[norm] = true
						a := HostAddress{
							ID:            "nodeaddr:" + n.ID + ":local:" + norm,
							IP:            norm,
							Version:       ver,
							Scope:         InferIPScope(norm),
							IsPrimary:     len(addrs) == 0,
							AutoCollected: true,
						}
						addrs = append(addrs, a)
						addrMap[a.ID] = addressOwner{HostID: hostID, HostName: n.Name, HostSource: HostSourceNode, Address: a}
					}
				}
			}
			// Extra manually added addresses on this node (e.g., IPv6 / secondary EIP)
			for _, extra := range s.store.GetNodeExtraAddresses(n.ID) {
				if seenIP[extra.IP] {
					continue
				}
				seenIP[extra.IP] = true
				extra.AutoCollected = false
				addrs = append(addrs, extra)
				addrMap[extra.ID] = addressOwner{HostID: hostID, HostName: n.Name, HostSource: HostSourceNode, Address: extra}
			}

			online := n.Online
			status := "ACTIVE"
			if !n.Online {
				status = "INACTIVE"
			}
			tags := append([]string(nil), n.Tags...)
			if tags == nil {
				tags = []string{}
			}
			hosts = append(hosts, UnifiedHost{
				ID:        hostID,
				Source:    HostSourceNode,
				NodeID:    n.ID,
				Name:      n.Name,
				Group:     n.Group,
				Online:    &online,
				Remark:    n.Note,
				Tags:      tags,
				Status:    status,
				Addresses: addrs,
				CreatedAt: n.CreatedAt,
				UpdatedAt: n.LastSeenAt,
			})
		}
	}

	// 2. Custom External Hosts
	for _, ch := range s.store.ListCustomHosts() {
		tags := append([]string(nil), ch.Tags...)
		if tags == nil {
			tags = []string{}
		}
		addrs := append([]HostAddress(nil), ch.Addresses...)
		if addrs == nil {
			addrs = []HostAddress{}
		}
		for _, a := range addrs {
			addrMap[a.ID] = addressOwner{HostID: ch.ID, HostName: ch.Name, HostSource: HostSourceCustom, Address: a}
		}
		hosts = append(hosts, UnifiedHost{
			ID:        ch.ID,
			Source:    HostSourceCustom,
			Name:      ch.Name,
			Remark:    ch.Remark,
			Tags:      tags,
			Status:    ch.Status,
			Addresses: addrs,
			CreatedAt: ch.CreatedAt,
			UpdatedAt: ch.UpdatedAt,
		})
	}

	// Attach recordCount & driftCount using current links + cached records
	links := s.store.ListLinks()
	recByKey := make(map[string]CachedRecord)
	for _, r := range s.store.ListAllRecords() {
		recByKey[r.ZoneID+":"+r.RemoteRecordID] = r
	}
	countByHost := make(map[string]int)
	driftByHost := make(map[string]int)
	for _, l := range links {
		owner, ok := addrMap[l.HostAddressID]
		if !ok {
			continue
		}
		countByHost[owner.HostID]++
		drift := computeLinkDrift(l, recByKey, owner.Address.IP)
		if drift != DriftNone {
			driftByHost[owner.HostID]++
		}
	}
	for i := range hosts {
		hosts[i].RecordCount = countByHost[hosts[i].ID]
		hosts[i].DriftCount = driftByHost[hosts[i].ID]
	}

	return hosts, addrMap
}

func computeLinkDrift(link RecordHostLink, recByKey map[string]CachedRecord, expectedIP string) DriftState {
	rec, ok := recByKey[link.ZoneID+":"+link.RemoteRecordID]
	if !ok {
		return DriftRecordGone
	}
	recNorm, _, ok1 := NormalizeIP(rec.Value)
	expNorm, _, ok2 := NormalizeIP(expectedIP)
	if ok1 && ok2 && recNorm == expNorm {
		return DriftNone
	}
	if strings.EqualFold(strings.TrimSpace(rec.Value), strings.TrimSpace(expectedIP)) {
		return DriftNone
	}
	return DriftValueChanged
}

func (s *Service) ListHosts(q, tag, source, status string) []UnifiedHost {
	hosts, _ := s.buildUnifiedHosts()
	q = strings.ToLower(strings.TrimSpace(q))
	tag = strings.ToLower(strings.TrimSpace(tag))
	source = strings.ToLower(strings.TrimSpace(source))
	status = strings.ToUpper(strings.TrimSpace(status))

	var out []UnifiedHost
	for _, h := range hosts {
		if source != "" && string(h.Source) != source {
			continue
		}
		if status != "" && h.Status != status {
			continue
		}
		if tag != "" {
			matched := false
			for _, t := range h.Tags {
				if strings.ToLower(t) == tag {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		if q != "" {
			hay := strings.ToLower(h.Name + " " + h.Remark + " " + h.Group + " " + strings.Join(h.Tags, " "))
			for _, a := range h.Addresses {
				hay += " " + strings.ToLower(a.IP)
			}
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, h)
	}
	if out == nil {
		out = []UnifiedHost{}
	}
	return out
}

func (s *Service) GetHost(id string) (UnifiedHost, error) {
	hosts, _ := s.buildUnifiedHosts()
	for _, h := range hosts {
		if h.ID == id {
			return h, nil
		}
	}
	return UnifiedHost{}, NewAPIError(404, "NOT_FOUND", "主机不存在")
}

func (s *Service) LookupHostByIP(rawIP string) []HostLookupHit {
	norm, _, ok := NormalizeIP(rawIP)
	if !ok {
		return []HostLookupHit{}
	}
	hosts, _ := s.buildUnifiedHosts()
	var hits []HostLookupHit
	for _, h := range hosts {
		for _, a := range h.Addresses {
			if a.IP == norm {
				hits = append(hits, HostLookupHit{
					HostID:     h.ID,
					HostName:   h.Name,
					HostSource: h.Source,
					AddressID:  a.ID,
					IP:         a.IP,
					Scope:      a.Scope,
				})
			}
		}
	}
	if hits == nil {
		hits = []HostLookupHit{}
	}
	return hits
}

type HostAddressInput struct {
	IP        string `json:"ip"`
	Scope     string `json:"scope,omitempty"`
	IsPrimary bool   `json:"isPrimary,omitempty"`
}

type CreateHostInput struct {
	Name      string             `json:"name"`
	Remark    string             `json:"remark,omitempty"`
	Tags      []string           `json:"tags,omitempty"`
	Status    string             `json:"status,omitempty"`
	Addresses []HostAddressInput `json:"addresses"`
}

func (s *Service) CreateCustomHost(in CreateHostInput) (UnifiedHost, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return UnifiedHost{}, NewAPIError(422, "VALIDATION_ERROR", "主机名不能为空")
	}
	if s.store.CustomHostNameExists(name, "") {
		return UnifiedHost{}, NewAPIError(409, "CONFLICT", "已存在同名外部主机")
	}
	if len(in.Addresses) == 0 {
		return UnifiedHost{}, NewAPIError(422, "VALIDATION_ERROR", "请至少填写一个 IP 地址")
	}

	var addrs []HostAddress
	seen := make(map[string]bool)
	hasPrimary := false
	for _, a := range in.Addresses {
		norm, ver, ok := NormalizeIP(a.IP)
		if !ok {
			return UnifiedHost{}, NewAPIError(422, "VALIDATION_ERROR", fmt.Sprintf("无效的 IP 地址: %s", a.IP))
		}
		if seen[norm] {
			continue
		}
		seen[norm] = true
		scope := strings.ToUpper(strings.TrimSpace(a.Scope))
		if scope != "PUBLIC" && scope != "PRIVATE" {
			scope = InferIPScope(norm)
		}
		if a.IsPrimary {
			hasPrimary = true
		}
		addrs = append(addrs, HostAddress{
			ID:        NewID("addr"),
			IP:        norm,
			Version:   ver,
			Scope:     scope,
			IsPrimary: a.IsPrimary,
		})
	}
	if len(addrs) > 0 && !hasPrimary {
		addrs[0].IsPrimary = true
	}

	status := strings.ToUpper(strings.TrimSpace(in.Status))
	if status != "ACTIVE" && status != "INACTIVE" {
		status = "ACTIVE"
	}
	tags := cleanTags(in.Tags)
	now := time.Now().UTC().Format(time.RFC3339)

	ch := CustomHost{
		ID:        NewID("host"),
		Name:      name,
		Remark:    strings.TrimSpace(in.Remark),
		Tags:      tags,
		Status:    status,
		Addresses: addrs,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.store.PutCustomHost(ch); err != nil {
		return UnifiedHost{}, NewAPIError(500, "STORE_ERROR", err.Error())
	}
	return s.GetHost(ch.ID)
}

type PatchHostInput struct {
	Name   *string  `json:"name,omitempty"`
	Remark *string  `json:"remark,omitempty"`
	Tags   []string `json:"tags,omitempty"`
	Status *string  `json:"status,omitempty"`
}

func (s *Service) PatchCustomHost(id string, in PatchHostInput) (UnifiedHost, error) {
	ch, ok := s.store.GetCustomHost(id)
	if !ok {
		return UnifiedHost{}, NewAPIError(404, "NOT_FOUND", "外部主机不存在（HostLens 节点请在服务器总览中编辑基本信息）")
	}
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return UnifiedHost{}, NewAPIError(422, "VALIDATION_ERROR", "主机名不能为空")
		}
		if s.store.CustomHostNameExists(name, id) {
			return UnifiedHost{}, NewAPIError(409, "CONFLICT", "已存在同名外部主机")
		}
		ch.Name = name
	}
	if in.Remark != nil {
		ch.Remark = strings.TrimSpace(*in.Remark)
	}
	if in.Tags != nil {
		ch.Tags = cleanTags(in.Tags)
	}
	if in.Status != nil {
		st := strings.ToUpper(strings.TrimSpace(*in.Status))
		if st != "ACTIVE" && st != "INACTIVE" {
			return UnifiedHost{}, NewAPIError(422, "VALIDATION_ERROR", "状态必须是 ACTIVE 或 INACTIVE")
		}
		ch.Status = st
	}
	ch.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := s.store.PutCustomHost(ch); err != nil {
		return UnifiedHost{}, NewAPIError(500, "STORE_ERROR", err.Error())
	}
	return s.GetHost(id)
}

func (s *Service) DeleteCustomHost(id string, force bool) error {
	if _, ok := s.store.GetCustomHost(id); !ok {
		return NewAPIError(404, "NOT_FOUND", "外部主机不存在")
	}
	usage := s.HostUsage(id)
	if len(usage) > 0 && !force {
		return NewAPIError(409, "HOST_IN_USE", fmt.Sprintf("该主机仍绑定了 %d 条 DNS 记录，请先解绑或强制删除", len(usage)))
	}
	if err := s.store.DeleteCustomHost(id); err != nil {
		return NewAPIError(500, "STORE_ERROR", err.Error())
	}
	return nil
}

func (s *Service) AddHostAddress(hostID string, in HostAddressInput) (UnifiedHost, error) {
	norm, ver, ok := NormalizeIP(in.IP)
	if !ok {
		return UnifiedHost{}, NewAPIError(422, "VALIDATION_ERROR", fmt.Sprintf("无效的 IP 地址: %s", in.IP))
	}
	scope := strings.ToUpper(strings.TrimSpace(in.Scope))
	if scope != "PUBLIC" && scope != "PRIVATE" {
		scope = InferIPScope(norm)
	}

	if strings.HasPrefix(hostID, "node:") {
		nodeID := strings.TrimPrefix(hostID, "node:")
		host, err := s.GetHost(hostID)
		if err != nil {
			return UnifiedHost{}, err
		}
		for _, a := range host.Addresses {
			if a.IP == norm {
				return UnifiedHost{}, NewAPIError(409, "CONFLICT", "该节点已包含此 IP 地址")
			}
		}
		extras := s.store.GetNodeExtraAddresses(nodeID)
		extras = append(extras, HostAddress{
			ID:        NewID("naddr"),
			IP:        norm,
			Version:   ver,
			Scope:     scope,
			IsPrimary: in.IsPrimary,
		})
		if err := s.store.SetNodeExtraAddresses(nodeID, extras); err != nil {
			return UnifiedHost{}, NewAPIError(500, "STORE_ERROR", err.Error())
		}
		return s.GetHost(hostID)
	}

	ch, exists := s.store.GetCustomHost(hostID)
	if !exists {
		return UnifiedHost{}, NewAPIError(404, "NOT_FOUND", "主机不存在")
	}
	for _, a := range ch.Addresses {
		if a.IP == norm {
			return UnifiedHost{}, NewAPIError(409, "CONFLICT", "该主机已包含此 IP 地址")
		}
	}
	if in.IsPrimary {
		for i := range ch.Addresses {
			ch.Addresses[i].IsPrimary = false
		}
	}
	ch.Addresses = append(ch.Addresses, HostAddress{
		ID:        NewID("addr"),
		IP:        norm,
		Version:   ver,
		Scope:     scope,
		IsPrimary: in.IsPrimary || len(ch.Addresses) == 0,
	})
	ch.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := s.store.PutCustomHost(ch); err != nil {
		return UnifiedHost{}, NewAPIError(500, "STORE_ERROR", err.Error())
	}
	return s.GetHost(hostID)
}

func (s *Service) RemoveHostAddress(hostID, addressID string) (UnifiedHost, error) {
	// Check if bound
	for _, l := range s.store.ListLinks() {
		if l.HostAddressID == addressID {
			return UnifiedHost{}, NewAPIError(409, "ADDRESS_IN_USE", "该 IP 地址仍有绑定的 DNS 记录，请先解绑")
		}
	}

	if strings.HasPrefix(hostID, "node:") {
		nodeID := strings.TrimPrefix(hostID, "node:")
		extras := s.store.GetNodeExtraAddresses(nodeID)
		next := make([]HostAddress, 0, len(extras))
		found := false
		for _, a := range extras {
			if a.ID == addressID {
				found = true
				continue
			}
			next = append(next, a)
		}
		if !found {
			return UnifiedHost{}, NewAPIError(400, "AUTO_ADDRESS", "节点自动采集的 IP 不可删除，仅可删除手动补充的额外 IP")
		}
		if err := s.store.SetNodeExtraAddresses(nodeID, next); err != nil {
			return UnifiedHost{}, NewAPIError(500, "STORE_ERROR", err.Error())
		}
		return s.GetHost(hostID)
	}

	ch, ok := s.store.GetCustomHost(hostID)
	if !ok {
		return UnifiedHost{}, NewAPIError(404, "NOT_FOUND", "主机不存在")
	}
	if len(ch.Addresses) <= 1 {
		return UnifiedHost{}, NewAPIError(422, "VALIDATION_ERROR", "外部主机至少需要保留一个 IP 地址")
	}
	next := make([]HostAddress, 0, len(ch.Addresses))
	found := false
	for _, a := range ch.Addresses {
		if a.ID == addressID {
			found = true
			continue
		}
		next = append(next, a)
	}
	if !found {
		return UnifiedHost{}, NewAPIError(404, "NOT_FOUND", "地址不存在")
	}
	hasPrimary := false
	for _, a := range next {
		if a.IsPrimary {
			hasPrimary = true
		}
	}
	if !hasPrimary && len(next) > 0 {
		next[0].IsPrimary = true
	}
	ch.Addresses = next
	ch.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := s.store.PutCustomHost(ch); err != nil {
		return UnifiedHost{}, NewAPIError(500, "STORE_ERROR", err.Error())
	}
	return s.GetHost(hostID)
}

func (s *Service) PreviewHostImport(text string) []HostImportRow {
	rows := ParseHostImportText(text)
	for i := range rows {
		if rows[i].Action == "error" {
			continue
		}
		if s.store.CustomHostNameExists(rows[i].Name, "") {
			rows[i].Action = "update"
		}
	}
	return rows
}

type ConfirmHostImportResult struct {
	Created int `json:"created"`
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
}

func (s *Service) ConfirmHostImport(text string) (ConfirmHostImportResult, error) {
	rows := s.PreviewHostImport(text)
	var res ConfirmHostImportResult
	now := time.Now().UTC().Format(time.RFC3339)
	existing := s.store.ListCustomHosts()
	byLower := make(map[string]CustomHost, len(existing))
	for _, h := range existing {
		byLower[strings.ToLower(strings.TrimSpace(h.Name))] = h
	}

	for _, r := range rows {
		if r.Action == "error" {
			res.Skipped++
			continue
		}
		lower := strings.ToLower(strings.TrimSpace(r.Name))
		if ch, ok := byLower[lower]; ok {
			seen := make(map[string]bool)
			for _, a := range ch.Addresses {
				seen[a.IP] = true
			}
			for _, ip := range r.IPs {
				norm, ver, ok := NormalizeIP(ip)
				if ok && !seen[norm] {
					seen[norm] = true
					ch.Addresses = append(ch.Addresses, HostAddress{
						ID:      NewID("addr"),
						IP:      norm,
						Version: ver,
						Scope:   InferIPScope(norm),
					})
				}
			}
			if r.Remark != "" {
				ch.Remark = r.Remark
			}
			if len(r.Tags) > 0 {
				ch.Tags = cleanTags(append(ch.Tags, r.Tags...))
			}
			ch.UpdatedAt = now
			if err := s.store.PutCustomHost(ch); err != nil {
				return res, NewAPIError(500, "STORE_ERROR", err.Error())
			}
			byLower[lower] = ch
			res.Updated++
		} else {
			var addrs []HostAddress
			for idx, ip := range r.IPs {
				norm, ver, ok := NormalizeIP(ip)
				if !ok {
					continue
				}
				addrs = append(addrs, HostAddress{
					ID:        NewID("addr"),
					IP:        norm,
					Version:   ver,
					Scope:     InferIPScope(norm),
					IsPrimary: idx == 0,
				})
			}
			ch := CustomHost{
				ID:        NewID("host"),
				Name:      r.Name,
				Remark:    r.Remark,
				Tags:      cleanTags(r.Tags),
				Status:    "ACTIVE",
				Addresses: addrs,
				CreatedAt: now,
				UpdatedAt: now,
			}
			if err := s.store.PutCustomHost(ch); err != nil {
				return res, NewAPIError(500, "STORE_ERROR", err.Error())
			}
			byLower[lower] = ch
			res.Created++
		}
	}
	return res, nil
}

func (s *Service) HostUsage(hostID string) []HostUsageRow {
	_, addrMap := s.buildUnifiedHosts()
	zones := s.store.ListZones("")
	zoneMap := make(map[string]ZoneRecord, len(zones))
	for _, z := range zones {
		zoneMap[z.ID] = z
	}
	accounts := s.store.ListAccounts()
	accName := make(map[string]string, len(accounts))
	for _, a := range accounts {
		accName[a.ID] = a.Name
	}
	recByKey := make(map[string]CachedRecord)
	for _, r := range s.store.ListAllRecords() {
		recByKey[r.ZoneID+":"+r.RemoteRecordID] = r
	}

	var rows []HostUsageRow
	for _, l := range s.store.ListLinks() {
		owner, ok := addrMap[l.HostAddressID]
		if !ok || owner.HostID != hostID {
			continue
		}
		z, zok := zoneMap[l.ZoneID]
		if !zok {
			continue
		}
		rec, rok := recByKey[l.ZoneID+":"+l.RemoteRecordID]
		drift := computeLinkDrift(l, recByKey, owner.Address.IP)
		if !rok {
			rows = append(rows, HostUsageRow{
				ZoneID:      z.ID,
				ZoneName:    z.Name,
				AccountID:   z.AccountID,
				AccountName: accName[z.AccountID],
				Provider:    z.Provider,
				RemoteID:    l.RemoteRecordID,
				Name:        "?",
				FQDN:        z.Name,
				Type:        "A",
				Value:       "(记录已删除)",
				Status:      RecordStatusDisable,
				Drift:       DriftRecordGone,
				AddressID:   l.HostAddressID,
			})
			continue
		}
		rows = append(rows, HostUsageRow{
			ZoneID:      z.ID,
			ZoneName:    z.Name,
			AccountID:   z.AccountID,
			AccountName: accName[z.AccountID],
			Provider:    z.Provider,
			RecordID:    rec.ID,
			RemoteID:    rec.RemoteRecordID,
			Name:        rec.Name,
			FQDN:        FQDNOf(z.Name, rec.Name),
			Type:        rec.Type,
			Value:       rec.Value,
			Line:        FormatLineInfo(z.Provider, rec.Line).Label,
			Status:      rec.Status,
			Drift:       drift,
			AddressID:   l.HostAddressID,
			SyncedAt:    rec.SyncedAt,
		})
	}
	if rows == nil {
		rows = []HostUsageRow{}
	}
	sort.Slice(rows, func(i, j int) bool {
		return rows[i].FQDN < rows[j].FQDN
	})
	return rows
}

// --- Records ---

func (s *Service) decorateRecords(zone ZoneRecord, cached []CachedRecord) ([]NormalizedRecord, int, int) {
	_, addrMap := s.buildUnifiedHosts()
	links := s.store.ListLinks()
	linkByRemote := make(map[string]RecordHostLink)
	for _, l := range links {
		if l.ZoneID == zone.ID {
			linkByRemote[l.RemoteRecordID] = l
		}
	}

	recByKey := make(map[string]CachedRecord, len(cached))
	for _, r := range cached {
		recByKey[r.ZoneID+":"+r.RemoteRecordID] = r
	}

	out := make([]NormalizedRecord, 0, len(cached))
	driftCount := 0
	boundCount := 0
	for _, r := range cached {
		nr := NormalizedRecord{
			ID:              r.ID,
			ZoneID:          r.ZoneID,
			RemoteID:        r.RemoteRecordID,
			Name:            r.Name,
			FQDN:            FQDNOf(zone.Name, r.Name),
			Type:            r.Type,
			Value:           r.Value,
			TTL:             r.TTL,
			Line:            FormatLineInfo(zone.Provider, r.Line),
			LineID:          r.LineID,
			Priority:        r.Priority,
			Weight:          r.Weight,
			Status:          r.Status,
			Remark:          r.Remark,
			RemoteUpdatedAt: r.RemoteUpdatedAt,
		}
		if l, ok := linkByRemote[r.RemoteRecordID]; ok {
			if owner, aok := addrMap[l.HostAddressID]; aok {
				drift := computeLinkDrift(l, recByKey, owner.Address.IP)
				boundCount++
				if drift != DriftNone {
					driftCount++
				}
				nr.Host = &HostLinkInfo{
					AddressID:  owner.Address.ID,
					HostID:     owner.HostID,
					HostName:   owner.HostName,
					HostSource: owner.HostSource,
					IP:         owner.Address.IP,
					Drift:      drift,
				}
			}
		}
		out = append(out, nr)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			if out[i].Name == "@" {
				return true
			}
			if out[j].Name == "@" {
				return false
			}
			return out[i].Name < out[j].Name
		}
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Value < out[j].Value
	})
	return out, boundCount, driftCount
}

func (s *Service) LoadZoneRecords(ctx context.Context, zoneID string, forceRefresh bool) (ZoneRecordsResponse, error) {
	zone, ok := s.store.GetZone(zoneID)
	if !ok {
		return ZoneRecordsResponse{}, NewAPIError(404, "NOT_FOUND", "域名不存在")
	}
	acc, ok := s.store.GetAccount(zone.AccountID)
	if !ok {
		return ZoneRecordsResponse{}, NewAPIError(404, "NOT_FOUND", "所属云账号不存在")
	}

	ttl := time.Duration(s.cfg.EffectiveRecordCacheTTL()) * time.Second
	needFetch := forceRefresh || zone.LastSyncedAt == ""
	if !needFetch {
		if ts, err := time.Parse(time.RFC3339, zone.LastSyncedAt); err != nil || time.Since(ts) > ttl {
			needFetch = true
		}
	}

	prov, err := s.makeProvider(acc)
	if err != nil {
		return ZoneRecordsResponse{}, err
	}

	cached := true
	if needFetch {
		rawRecords, err := prov.ListRecords(ctx, ZoneRef{ID: zone.ID, Name: zone.Name, RemoteZoneID: zone.RemoteZoneID})
		if err != nil {
			return ZoneRecordsResponse{}, err
		}
		now := time.Now().UTC().Format(time.RFC3339)
		existing := s.store.ListRecords(zone.ID)
		idByRemote := make(map[string]string, len(existing))
		for _, r := range existing {
			idByRemote[r.RemoteRecordID] = r.ID
		}
		next := make([]CachedRecord, 0, len(rawRecords))
		for _, r := range rawRecords {
			id := idByRemote[r.RemoteID]
			if id == "" {
				id = NewID("rec")
			}
			next = append(next, CachedRecord{
				ID:              id,
				ZoneID:          zone.ID,
				Provider:        zone.Provider,
				RemoteRecordID:  r.RemoteID,
				Name:            NormalizeRecordName(r.Name),
				Type:            strings.ToUpper(r.Type),
				Value:           r.Value,
				TTL:             r.TTL,
				Line:            r.Line,
				LineID:          r.LineID,
				Priority:        r.Priority,
				Weight:          r.Weight,
				Status:          r.Status,
				Remark:          r.Remark,
				RemoteUpdatedAt: r.RemoteUpdatedAt,
				SyncedAt:        now,
			})
		}
		if err := s.store.ReplaceZoneRecords(zone.ID, next, now); err != nil {
			return ZoneRecordsResponse{}, NewAPIError(500, "STORE_ERROR", err.Error())
		}
		zone.LastSyncedAt = now
		zone.RecordCount = len(next)
		cached = false
	}

	recs := s.store.ListRecords(zone.ID)
	normalized, boundCount, driftCount := s.decorateRecords(zone, recs)
	return ZoneRecordsResponse{
		Zone: ZoneSummary{
			ID:           zone.ID,
			AccountID:    zone.AccountID,
			AccountName:  acc.Name,
			Provider:     zone.Provider,
			Name:         zone.Name,
			RecordCount:  len(recs),
			GradeTitle:   zone.GradeTitle,
			VipEndAt:     zone.VipEndAt,
			Status:       zone.Status,
			DefaultTTL:   zone.DefaultTTL,
			LastSyncedAt: zone.LastSyncedAt,
		},
		Readonly:     s.cfg.Readonly || acc.Readonly,
		GlobalRO:     s.cfg.Readonly,
		Cached:       cached,
		SyncedAt:     zone.LastSyncedAt,
		Records:      normalized,
		DriftCount:   driftCount,
		BoundCount:   boundCount,
		Capabilities: prov.Capabilities(),
	}, nil
}

func (s *Service) resolveRecordHostInput(in *RecordInput) (*addressOwner, error) {
	if in.HostAddressID == nil || strings.TrimSpace(*in.HostAddressID) == "" {
		return nil, nil
	}
	if !IsHostBindableType(in.Type) {
		return nil, NewAPIError(422, "VALIDATION_ERROR", "只有 A / AAAA 记录可以绑定主机")
	}
	_, addrMap := s.buildUnifiedHosts()
	owner, ok := addrMap[strings.TrimSpace(*in.HostAddressID)]
	if !ok {
		return nil, NewAPIError(404, "NOT_FOUND", "所选主机地址不存在")
	}
	expVer := ExpectedIPVersion(in.Type)
	if owner.Address.Version != expVer {
		return nil, NewAPIError(422, "VALIDATION_ERROR", fmt.Sprintf("%s 记录需要 IPv%d 地址，所选地址为 IPv%d", in.Type, expVer, owner.Address.Version))
	}
	in.Value = owner.Address.IP
	return &owner, nil
}

func (s *Service) CreateRecord(ctx context.Context, zoneID string, in RecordInput) (NormalizedRecord, error) {
	zone, ok := s.store.GetZone(zoneID)
	if !ok {
		return NormalizedRecord{}, NewAPIError(404, "NOT_FOUND", "域名不存在")
	}
	acc, ok := s.store.GetAccount(zone.AccountID)
	if !ok {
		return NormalizedRecord{}, NewAPIError(404, "NOT_FOUND", "所属云账号不存在")
	}
	if err := s.assertWritable(acc); err != nil {
		return NormalizedRecord{}, err
	}

	in.Name = NormalizeRecordName(in.Name)
	in.Type = strings.ToUpper(strings.TrimSpace(in.Type))
	if in.Type == "" {
		return NormalizedRecord{}, NewAPIError(422, "VALIDATION_ERROR", "记录类型不能为空")
	}
	if in.TTL <= 0 {
		in.TTL = 600
	}
	owner, err := s.resolveRecordHostInput(&in)
	if err != nil {
		return NormalizedRecord{}, err
	}
	if strings.TrimSpace(in.Value) == "" {
		return NormalizedRecord{}, NewAPIError(422, "VALIDATION_ERROR", "记录值不能为空")
	}

	prov, err := s.makeProvider(acc)
	if err != nil {
		return NormalizedRecord{}, err
	}
	raw, reqID, err := prov.CreateRecord(ctx, ZoneRef{ID: zone.ID, Name: zone.Name, RemoteZoneID: zone.RemoteZoneID}, in)
	now := time.Now().UTC().Format(time.RFC3339)
	if err != nil {
		s.recordAudit(acc.ID, zone.ID, zone.Name, "record.create", nil, in, "failed", err, reqID)
		return NormalizedRecord{}, err
	}

	cached := CachedRecord{
		ID:              NewID("rec"),
		ZoneID:          zone.ID,
		Provider:        zone.Provider,
		RemoteRecordID:  raw.RemoteID,
		Name:            NormalizeRecordName(raw.Name),
		Type:            strings.ToUpper(raw.Type),
		Value:           raw.Value,
		TTL:             raw.TTL,
		Line:            raw.Line,
		LineID:          raw.LineID,
		Priority:        raw.Priority,
		Weight:          raw.Weight,
		Status:          raw.Status,
		Remark:          raw.Remark,
		RemoteUpdatedAt: raw.RemoteUpdatedAt,
		SyncedAt:        now,
	}
	_ = s.store.UpsertRecord(cached)
	if owner != nil {
		_ = s.store.UpsertLink(RecordHostLink{
			ZoneID:         zone.ID,
			RemoteRecordID: raw.RemoteID,
			HostSource:     owner.HostSource,
			HostID:         owner.HostID,
			HostAddressID:  owner.Address.ID,
			Drift:          DriftNone,
			CreatedAt:      now,
			CheckedAt:      now,
		})
	}
	s.recordAudit(acc.ID, zone.ID, zone.Name, "record.create", nil, cached, "ok", nil, reqID)

	list, _, _ := s.decorateRecords(zone, []CachedRecord{cached})
	return list[0], nil
}

func (s *Service) UpdateRecord(ctx context.Context, zoneID, remoteID string, in RecordInput) (NormalizedRecord, error) {
	zone, ok := s.store.GetZone(zoneID)
	if !ok {
		return NormalizedRecord{}, NewAPIError(404, "NOT_FOUND", "域名不存在")
	}
	acc, ok := s.store.GetAccount(zone.AccountID)
	if !ok {
		return NormalizedRecord{}, NewAPIError(404, "NOT_FOUND", "所属云账号不存在")
	}
	if err := s.assertWritable(acc); err != nil {
		return NormalizedRecord{}, err
	}

	before, _ := s.store.GetRecord(zoneID, remoteID)
	in.Name = NormalizeRecordName(in.Name)
	in.Type = strings.ToUpper(strings.TrimSpace(in.Type))
	if in.TTL <= 0 {
		in.TTL = 600
	}
	owner, err := s.resolveRecordHostInput(&in)
	if err != nil {
		return NormalizedRecord{}, err
	}
	if strings.TrimSpace(in.Value) == "" {
		return NormalizedRecord{}, NewAPIError(422, "VALIDATION_ERROR", "记录值不能为空")
	}

	prov, err := s.makeProvider(acc)
	if err != nil {
		return NormalizedRecord{}, err
	}
	raw, reqID, err := prov.UpdateRecord(ctx, ZoneRef{ID: zone.ID, Name: zone.Name, RemoteZoneID: zone.RemoteZoneID}, remoteID, in)
	now := time.Now().UTC().Format(time.RFC3339)
	if err != nil {
		s.recordAudit(acc.ID, zone.ID, zone.Name, "record.update", before, in, "failed", err, reqID)
		return NormalizedRecord{}, err
	}

	cached := CachedRecord{
		ID:              before.ID,
		ZoneID:          zone.ID,
		Provider:        zone.Provider,
		RemoteRecordID:  raw.RemoteID,
		Name:            NormalizeRecordName(raw.Name),
		Type:            strings.ToUpper(raw.Type),
		Value:           raw.Value,
		TTL:             raw.TTL,
		Line:            raw.Line,
		LineID:          raw.LineID,
		Priority:        raw.Priority,
		Weight:          raw.Weight,
		Status:          raw.Status,
		Remark:          raw.Remark,
		RemoteUpdatedAt: raw.RemoteUpdatedAt,
		SyncedAt:        now,
	}
	_ = s.store.UpsertRecord(cached)
	if owner != nil {
		_ = s.store.UpsertLink(RecordHostLink{
			ZoneID:         zone.ID,
			RemoteRecordID: raw.RemoteID,
			HostSource:     owner.HostSource,
			HostID:         owner.HostID,
			HostAddressID:  owner.Address.ID,
			Drift:          DriftNone,
			CreatedAt:      now,
			CheckedAt:      now,
		})
	} else if in.UnbindHost || !IsHostBindableType(in.Type) {
		_ = s.store.DeleteLink(zone.ID, remoteID)
	}
	s.recordAudit(acc.ID, zone.ID, zone.Name, "record.update", before, cached, "ok", nil, reqID)

	list, _, _ := s.decorateRecords(zone, []CachedRecord{cached})
	return list[0], nil
}

func (s *Service) RecordDependents(zoneID, remoteID string) []NormalizedRecord {
	zone, ok := s.store.GetZone(zoneID)
	if !ok {
		return []NormalizedRecord{}
	}
	target, ok := s.store.GetRecord(zoneID, remoteID)
	if !ok {
		return []NormalizedRecord{}
	}
	targetFQDN := FQDNOf(zone.Name, target.Name)

	var deps []NormalizedRecord
	for _, z := range s.store.ListZones("") {
		for _, r := range s.store.ListRecords(z.ID) {
			if strings.EqualFold(r.Type, "CNAME") && NormalizeFQDN(r.Value) == targetFQDN {
				if z.ID == zoneID && r.RemoteRecordID == remoteID {
					continue
				}
				deps = append(deps, NormalizedRecord{
					ID:       r.ID,
					ZoneID:   z.ID,
					RemoteID: r.RemoteRecordID,
					Name:     r.Name,
					FQDN:     FQDNOf(z.Name, r.Name),
					Type:     r.Type,
					Value:    r.Value,
					TTL:      r.TTL,
					Line:     FormatLineInfo(z.Provider, r.Line),
					Status:   r.Status,
				})
			}
		}
	}
	if deps == nil {
		deps = []NormalizedRecord{}
	}
	return deps
}

func (s *Service) DeleteRecord(ctx context.Context, zoneID, remoteID string, force bool) error {
	zone, ok := s.store.GetZone(zoneID)
	if !ok {
		return NewAPIError(404, "NOT_FOUND", "域名不存在")
	}
	acc, ok := s.store.GetAccount(zone.AccountID)
	if !ok {
		return NewAPIError(404, "NOT_FOUND", "所属云账号不存在")
	}
	if err := s.assertWritable(acc); err != nil {
		return err
	}
	if !force {
		deps := s.RecordDependents(zoneID, remoteID)
		if len(deps) > 0 {
			return NewAPIError(409, "HAS_DEPENDENTS", fmt.Sprintf("有 %d 条 CNAME 记录指向此记录，请先处理或勾选强制删除", len(deps)))
		}
	}
	before, _ := s.store.GetRecord(zoneID, remoteID)
	prov, err := s.makeProvider(acc)
	if err != nil {
		return err
	}
	reqID, err := prov.DeleteRecord(ctx, ZoneRef{ID: zone.ID, Name: zone.Name, RemoteZoneID: zone.RemoteZoneID}, remoteID)
	if err != nil {
		s.recordAudit(acc.ID, zone.ID, zone.Name, "record.delete", before, nil, "failed", err, reqID)
		return err
	}
	_ = s.store.DeleteRecord(zoneID, remoteID)
	_ = s.store.DeleteLink(zoneID, remoteID)
	s.recordAudit(acc.ID, zone.ID, zone.Name, "record.delete", before, nil, "ok", nil, reqID)
	return nil
}

func (s *Service) ToggleRecordStatus(ctx context.Context, zoneID, remoteID string, status RecordStatus) (NormalizedRecord, error) {
	if status != RecordStatusEnable && status != RecordStatusDisable {
		return NormalizedRecord{}, NewAPIError(422, "VALIDATION_ERROR", "状态必须是 ENABLE 或 DISABLE")
	}
	zone, ok := s.store.GetZone(zoneID)
	if !ok {
		return NormalizedRecord{}, NewAPIError(404, "NOT_FOUND", "域名不存在")
	}
	acc, ok := s.store.GetAccount(zone.AccountID)
	if !ok {
		return NormalizedRecord{}, NewAPIError(404, "NOT_FOUND", "所属云账号不存在")
	}
	if err := s.assertWritable(acc); err != nil {
		return NormalizedRecord{}, err
	}
	before, ok := s.store.GetRecord(zoneID, remoteID)
	if !ok {
		return NormalizedRecord{}, NewAPIError(404, "NOT_FOUND", "记录不存在")
	}
	prov, err := s.makeProvider(acc)
	if err != nil {
		return NormalizedRecord{}, err
	}
	reqID, err := prov.SetStatus(ctx, ZoneRef{ID: zone.ID, Name: zone.Name, RemoteZoneID: zone.RemoteZoneID}, remoteID, status)
	if err != nil {
		s.recordAudit(acc.ID, zone.ID, zone.Name, "record.status", before, map[string]any{"status": status}, "failed", err, reqID)
		return NormalizedRecord{}, err
	}
	after := before
	after.Status = status
	after.SyncedAt = time.Now().UTC().Format(time.RFC3339)
	_ = s.store.UpsertRecord(after)
	s.recordAudit(acc.ID, zone.ID, zone.Name, "record.status", before, after, "ok", nil, reqID)
	list, _, _ := s.decorateRecords(zone, []CachedRecord{after})
	return list[0], nil
}

func (s *Service) ZoneLines(ctx context.Context, zoneID string) ([]LineOption, error) {
	zone, ok := s.store.GetZone(zoneID)
	if !ok {
		return nil, NewAPIError(404, "NOT_FOUND", "域名不存在")
	}
	acc, ok := s.store.GetAccount(zone.AccountID)
	if !ok {
		return nil, NewAPIError(404, "NOT_FOUND", "所属云账号不存在")
	}
	prov, err := s.makeProvider(acc)
	if err != nil {
		return nil, err
	}
	return prov.ListLines(ctx, ZoneRef{ID: zone.ID, Name: zone.Name, RemoteZoneID: zone.RemoteZoneID})
}

func (s *Service) ZoneRecordTypes(ctx context.Context, zoneID string) ([]string, error) {
	zone, ok := s.store.GetZone(zoneID)
	if !ok {
		return nil, NewAPIError(404, "NOT_FOUND", "域名不存在")
	}
	acc, ok := s.store.GetAccount(zone.AccountID)
	if !ok {
		return nil, NewAPIError(404, "NOT_FOUND", "所属云账号不存在")
	}
	prov, err := s.makeProvider(acc)
	if err != nil {
		return nil, err
	}
	return prov.ListRecordTypes(ctx, ZoneRef{ID: zone.ID, Name: zone.Name, RemoteZoneID: zone.RemoteZoneID})
}

// --- Host Matching (Scan unbound A/AAAA records matching host IPs) ---

func (s *Service) HostMatchSuggestions() []HostMatchItem {
	hosts, _ := s.buildUnifiedHosts()
	byIP := make(map[string][]HostLookupHit)
	for _, h := range hosts {
		for _, a := range h.Addresses {
			byIP[a.IP] = append(byIP[a.IP], HostLookupHit{
				HostID:     h.ID,
				HostName:   h.Name,
				HostSource: h.Source,
				AddressID:  a.ID,
				IP:         a.IP,
				Scope:      a.Scope,
			})
		}
	}

	linked := make(map[string]bool)
	for _, l := range s.store.ListLinks() {
		linked[l.ZoneID+":"+l.RemoteRecordID] = true
	}

	accounts := s.store.ListAccounts()
	accName := make(map[string]string, len(accounts))
	for _, a := range accounts {
		accName[a.ID] = a.Name
	}

	var items []HostMatchItem
	for _, z := range s.store.ListZones("") {
		for _, r := range s.store.ListRecords(z.ID) {
			if !IsHostBindableType(r.Type) {
				continue
			}
			if linked[z.ID+":"+r.RemoteRecordID] {
				continue
			}
			norm, _, ok := NormalizeIP(r.Value)
			if !ok {
				continue
			}
			cands := byIP[norm]
			if len(cands) == 0 {
				continue
			}
			items = append(items, HostMatchItem{
				ZoneID:      z.ID,
				ZoneName:    z.Name,
				AccountName: accName[z.AccountID],
				Provider:    z.Provider,
				RemoteID:    r.RemoteRecordID,
				Name:        r.Name,
				FQDN:        FQDNOf(z.Name, r.Name),
				Type:        r.Type,
				Value:       r.Value,
				Line:        FormatLineInfo(z.Provider, r.Line).Label,
				Candidates:  cands,
				Ambiguous:   len(cands) > 1,
			})
		}
	}
	if items == nil {
		items = []HostMatchItem{}
	}
	return items
}

type BindMatchItem struct {
	ZoneID    string `json:"zoneId"`
	RemoteID  string `json:"remoteId"`
	AddressID string `json:"addressId"`
}

func (s *Service) BindHostMatches(items []BindMatchItem) (int, error) {
	_, addrMap := s.buildUnifiedHosts()
	now := time.Now().UTC().Format(time.RFC3339)
	bound := 0
	for _, item := range items {
		owner, ok := addrMap[item.AddressID]
		if !ok {
			continue
		}
		if _, ok := s.store.GetRecord(item.ZoneID, item.RemoteID); !ok {
			continue
		}
		if err := s.store.UpsertLink(RecordHostLink{
			ZoneID:         item.ZoneID,
			RemoteRecordID: item.RemoteID,
			HostSource:     owner.HostSource,
			HostID:         owner.HostID,
			HostAddressID:  owner.Address.ID,
			Drift:          DriftNone,
			CreatedAt:      now,
			CheckedAt:      now,
		}); err != nil {
			return bound, NewAPIError(500, "STORE_ERROR", err.Error())
		}
		bound++
	}
	return bound, nil
}

// --- Rollout (Change Host IP & Sync to Cloud DNS) ---

func (s *Service) PlanAddressChange(hostID, addressID, newIPRaw string) (RolloutPlan, error) {
	_, addrMap := s.buildUnifiedHosts()
	owner, ok := addrMap[addressID]
	if !ok || owner.HostID != hostID {
		return RolloutPlan{}, NewAPIError(404, "NOT_FOUND", "主机地址不存在")
	}

	// For auto-collected node addresses, newIPRaw can be empty to mean "sync drifted records to the node's current auto-collected IP"
	targetIP := owner.Address.IP
	targetVer := owner.Address.Version
	if strings.TrimSpace(newIPRaw) != "" {
		norm, ver, ok := NormalizeIP(newIPRaw)
		if !ok {
			return RolloutPlan{}, NewAPIError(422, "VALIDATION_ERROR", "新 IP 格式不合法")
		}
		if ver != owner.Address.Version {
			return RolloutPlan{}, NewAPIError(422, "VALIDATION_ERROR", fmt.Sprintf("新 IP 必须保持为 IPv%d", owner.Address.Version))
		}
		targetIP = norm
		targetVer = ver
	}

	zones := s.store.ListZones("")
	zoneMap := make(map[string]ZoneRecord, len(zones))
	for _, z := range zones {
		zoneMap[z.ID] = z
	}
	accounts := s.store.ListAccounts()
	accMap := make(map[string]AccountRecord, len(accounts))
	for _, a := range accounts {
		accMap[a.ID] = a
	}

	var items []RolloutPlanItem
	hasReadonly := s.cfg.Readonly
	for _, l := range s.store.ListLinks() {
		if l.HostAddressID != addressID {
			continue
		}
		z, zok := zoneMap[l.ZoneID]
		if !zok {
			continue
		}
		rec, rok := s.store.GetRecord(l.ZoneID, l.RemoteRecordID)
		if !rok {
			continue
		}
		// Skip if record already equals targetIP
		if recNorm, _, ok := NormalizeIP(rec.Value); ok && recNorm == targetIP {
			continue
		}
		acc := accMap[z.AccountID]
		ro := s.cfg.Readonly || acc.Readonly
		if ro {
			hasReadonly = true
		}
		items = append(items, RolloutPlanItem{
			ZoneID:      z.ID,
			ZoneName:    z.Name,
			AccountID:   z.AccountID,
			AccountName: acc.Name,
			Provider:    z.Provider,
			RemoteID:    rec.RemoteRecordID,
			FQDN:        FQDNOf(z.Name, rec.Name),
			Type:        rec.Type,
			Line:        FormatLineInfo(z.Provider, rec.Line).Label,
			CurrentIP:   rec.Value,
			NewIP:       targetIP,
			Readonly:    ro,
			Drift:       l.Drift,
		})
	}
	if items == nil {
		items = []RolloutPlanItem{}
	}
	return RolloutPlan{
		HostID:        owner.HostID,
		HostName:      owner.HostName,
		HostSource:    owner.HostSource,
		AddressID:     owner.Address.ID,
		OldIP:         owner.Address.IP,
		NewIP:         targetIP,
		Version:       targetVer,
		AffectedCount: len(items),
		HasReadonly:   hasReadonly,
		Items:         items,
	}, nil
}

func (s *Service) ApplyAddressChange(ctx context.Context, hostID, addressID, newIPRaw string, expectedCount int) (RolloutResult, error) {
	if s.cfg.Readonly {
		return RolloutResult{}, NewAPIError(403, "READONLY_MODE", "当前 DNS 模块处于全局只读模式")
	}
	plan, err := s.PlanAddressChange(hostID, addressID, newIPRaw)
	if err != nil {
		return RolloutResult{}, err
	}
	if expectedCount >= 0 && plan.AffectedCount != expectedCount {
		return RolloutResult{}, NewAPIError(409, "PLAN_CHANGED", fmt.Sprintf("受影响记录数已变化（预期 %d，实际 %d），请重新预览", expectedCount, plan.AffectedCount))
	}
	if plan.HasReadonly {
		return RolloutResult{}, NewAPIError(403, "ACCOUNT_READONLY", "受影响的记录中包含只读账号，无法执行批量同步")
	}

	res := RolloutResult{
		OldIP:   plan.OldIP,
		NewIP:   plan.NewIP,
		Results: make([]RolloutItemResult, 0, len(plan.Items)),
	}

	for _, item := range plan.Items {
		rec, ok := s.store.GetRecord(item.ZoneID, item.RemoteID)
		if !ok {
			res.Failed++
			res.Results = append(res.Results, RolloutItemResult{
				ZoneID:       item.ZoneID,
				ZoneName:     item.ZoneName,
				RemoteID:     item.RemoteID,
				FQDN:         item.FQDN,
				OK:           false,
				ErrorCode:    "NOT_FOUND",
				ErrorMessage: "本地缓存中未找到记录",
			})
			continue
		}
		remark := rec.Remark
		_, err := s.UpdateRecord(ctx, item.ZoneID, item.RemoteID, RecordInput{
			Name:          rec.Name,
			Type:          rec.Type,
			Value:         plan.NewIP,
			TTL:           rec.TTL,
			Line:          rec.Line,
			LineID:        rec.LineID,
			Priority:      rec.Priority,
			Weight:        rec.Weight,
			Status:        rec.Status,
			Remark:        &remark,
			HostAddressID: nil, // preserve existing link
		})
		if err != nil {
			res.Failed++
			ir := RolloutItemResult{
				ZoneID:       item.ZoneID,
				ZoneName:     item.ZoneName,
				RemoteID:     item.RemoteID,
				FQDN:         item.FQDN,
				OK:           false,
				ErrorMessage: err.Error(),
			}
			if apiErr, ok := err.(*APIError); ok {
				ir.ErrorCode = apiErr.Code
				ir.ProviderCode = apiErr.ProviderCode
				ir.RequestID = apiErr.RequestID
				ir.ErrorMessage = apiErr.Message
			}
			res.Results = append(res.Results, ir)
			continue
		}
		res.Succeeded++
		res.Results = append(res.Results, RolloutItemResult{
			ZoneID:   item.ZoneID,
			ZoneName: item.ZoneName,
			RemoteID: item.RemoteID,
			FQDN:     item.FQDN,
			OK:       true,
		})
	}

	// Only update stored host address IP if all cloud records succeeded and address is editable
	if res.Failed == 0 && plan.NewIP != plan.OldIP {
		if strings.HasPrefix(hostID, "node:") {
			nodeID := strings.TrimPrefix(hostID, "node:")
			extras := s.store.GetNodeExtraAddresses(nodeID)
			for i := range extras {
				if extras[i].ID == addressID {
					extras[i].IP = plan.NewIP
					if err := s.store.SetNodeExtraAddresses(nodeID, extras); err == nil {
						res.HostUpdated = true
					}
					break
				}
			}
		} else if ch, ok := s.store.GetCustomHost(hostID); ok {
			for i := range ch.Addresses {
				if ch.Addresses[i].ID == addressID {
					ch.Addresses[i].IP = plan.NewIP
					ch.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
					if err := s.store.PutCustomHost(ch); err == nil {
						res.HostUpdated = true
					}
					break
				}
			}
		}
	} else if res.Failed == 0 && plan.NewIP == plan.OldIP {
		res.HostUpdated = true
	}

	return res, nil
}

// --- Search, Audit & Caddy Linkage ---

func (s *Service) Search(q string) SearchResult {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return SearchResult{Zones: []ZoneSummary{}, Records: []NormalizedRecord{}, Hosts: []UnifiedHost{}}
	}
	var zones []ZoneSummary
	for _, z := range s.ListZones("") {
		if strings.Contains(strings.ToLower(z.Name+" "+z.AccountName), q) {
			zones = append(zones, z)
		}
	}
	var records []NormalizedRecord
	for _, z := range s.store.ListZones("") {
		decs, _, _ := s.decorateRecords(z, s.store.ListRecords(z.ID))
		for _, r := range decs {
			hay := strings.ToLower(r.FQDN + " " + r.Name + " " + r.Value + " " + r.Remark + " " + r.Type)
			if r.Host != nil {
				hay += " " + strings.ToLower(r.Host.HostName)
			}
			if strings.Contains(hay, q) {
				records = append(records, r)
				if len(records) >= 100 {
					break
				}
			}
		}
		if len(records) >= 100 {
			break
		}
	}
	hosts := s.ListHosts(q, "", "", "")
	if zones == nil {
		zones = []ZoneSummary{}
	}
	if records == nil {
		records = []NormalizedRecord{}
	}
	return SearchResult{Zones: zones, Records: records, Hosts: hosts}
}

func (s *Service) ListAudit(zoneID, accountID string, page, pageSize int) ([]AuditEntry, int) {
	return s.store.ListAudit(zoneID, accountID, page, pageSize)
}

func (s *Service) ListCnameTargets() []CnameTargetOption {
	type agg struct {
		fqdn     string
		zoneID   string
		zoneName string
		typeSet  map[string]bool
		summaries []string
	}
	byFQDN := make(map[string]*agg)
	for _, z := range s.store.ListZones("") {
		decs, _, _ := s.decorateRecords(z, s.store.ListRecords(z.ID))
		for _, r := range decs {
			t := strings.ToUpper(r.Type)
			if t != "A" && t != "AAAA" && t != "CNAME" {
				continue
			}
			fqdn := NormalizeFQDN(r.FQDN)
			if fqdn == "" || strings.HasPrefix(fqdn, "*.") || strings.Contains(fqdn, "*") {
				continue
			}
			item, ok := byFQDN[fqdn]
			if !ok {
				item = &agg{
					fqdn:     fqdn,
					zoneID:   z.ID,
					zoneName: z.Name,
					typeSet:  make(map[string]bool),
				}
				byFQDN[fqdn] = item
			}
			item.typeSet[t] = true
			if len(item.summaries) < 2 {
				if r.Host != nil && r.Host.HostName != "" {
					item.summaries = append(item.summaries, fmt.Sprintf("%s · %s %s", t, r.Host.HostName, r.Value))
				} else {
					item.summaries = append(item.summaries, fmt.Sprintf("%s · %s", t, r.Value))
				}
			}
		}
	}

	out := make([]CnameTargetOption, 0, len(byFQDN))
	for _, item := range byFQDN {
		types := make([]string, 0, len(item.typeSet))
		for t := range item.typeSet {
			types = append(types, t)
		}
		sort.Strings(types)
		out = append(out, CnameTargetOption{
			FQDN:     item.fqdn,
			ZoneID:   item.zoneID,
			ZoneName: item.zoneName,
			Types:    types,
			Summary:  strings.Join(item.summaries, " / "),
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ZoneName != out[j].ZoneName {
			return out[i].ZoneName < out[j].ZoneName
		}
		return out[i].FQDN < out[j].FQDN
	})
	return out
}

func (s *Service) DomainResolutions(domains []string) map[string]DomainResolutionInfo {
	out := make(map[string]DomainResolutionInfo)
	if len(domains) == 0 {
		return out
	}
	want := make(map[string]bool, len(domains))
	for _, d := range domains {
		norm := NormalizeFQDN(d)
		if norm != "" {
			want[norm] = true
		}
	}
	for _, z := range s.store.ListZones("") {
		decs, _, _ := s.decorateRecords(z, s.store.ListRecords(z.ID))
		byFQDN := make(map[string][]NormalizedRecord)
		for _, r := range decs {
			fqdn := NormalizeFQDN(r.FQDN)
			if want[fqdn] {
				byFQDN[fqdn] = append(byFQDN[fqdn], r)
			}
		}
		for fqdn, list := range byFQDN {
			var summaries []string
			hasDrift := false
			allActive := len(list) > 0
			for _, r := range list {
				if r.Type != "A" && r.Type != "AAAA" && r.Type != "CNAME" {
					continue
				}
				summaries = append(summaries, fmt.Sprintf("%s → %s", r.Type, r.Value))
				if r.Host != nil && r.Host.Drift != DriftNone {
					hasDrift = true
				}
				if r.Status != RecordStatusEnable {
					allActive = false
				}
			}
			if len(summaries) == 0 {
				continue
			}
			out[fqdn] = DomainResolutionInfo{
				Domain:    fqdn,
				ZoneID:    z.ID,
				ZoneName:  z.Name,
				Provider:  z.Provider,
				Records:   summaries,
				HasDrift:  hasDrift,
				AllActive: allActive,
			}
		}
	}
	return out
}

func (s *Service) recordAudit(accountID, zoneID, zoneName, action string, before, after any, result string, err error, reqID string) {
	entry := AuditEntry{
		AccountID: accountID,
		ZoneID:    zoneID,
		ZoneName:  zoneName,
		Action:    action,
		Before:    before,
		After:     after,
		Result:    result,
		RequestID: reqID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err != nil {
		entry.ErrorMessage = RedactSecrets(err.Error())
		if apiErr, ok := err.(*APIError); ok {
			entry.ErrorCode = apiErr.Code
			if apiErr.RequestID != "" {
				entry.RequestID = apiErr.RequestID
			}
		}
	}
	_ = s.store.AppendAudit(entry)
}

func cleanTags(tags []string) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	return out
}
