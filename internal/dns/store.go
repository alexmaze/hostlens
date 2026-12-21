package dns

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

const maxAuditEntries = 2000

type hostsFileData struct {
	CustomHosts        []CustomHost             `json:"custom_hosts"`
	NodeExtraAddresses map[string][]HostAddress `json:"node_extra_addresses"`
}

type Store struct {
	mu  sync.RWMutex
	dir string

	accounts           []AccountRecord
	zones              []ZoneRecord
	recordsByZone      map[string][]CachedRecord
	customHosts        []CustomHost
	nodeExtraAddresses map[string][]HostAddress
	links              []RecordHostLink
	audits             []AuditEntry
}

func NewStore(dataDir string) (*Store, error) {
	dnsDir := filepath.Join(dataDir, "dns")
	if err := os.MkdirAll(dnsDir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{
		dir:                dnsDir,
		recordsByZone:      make(map[string][]CachedRecord),
		nodeExtraAddresses: make(map[string][]HostAddress),
	}
	if err := s.loadAll(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Dir() string {
	return s.dir
}

func (s *Store) loadAll() error {
	if err := readJSONFile(filepath.Join(s.dir, "accounts.json"), &s.accounts); err != nil {
		return err
	}
	if err := readJSONFile(filepath.Join(s.dir, "zones.json"), &s.zones); err != nil {
		return err
	}
	if err := readJSONFile(filepath.Join(s.dir, "records.json"), &s.recordsByZone); err != nil {
		return err
	}
	if s.recordsByZone == nil {
		s.recordsByZone = make(map[string][]CachedRecord)
	}
	var hf hostsFileData
	if err := readJSONFile(filepath.Join(s.dir, "hosts.json"), &hf); err != nil {
		return err
	}
	s.customHosts = hf.CustomHosts
	if hf.NodeExtraAddresses != nil {
		s.nodeExtraAddresses = hf.NodeExtraAddresses
	}
	if err := readJSONFile(filepath.Join(s.dir, "links.json"), &s.links); err != nil {
		return err
	}
	if err := readJSONFile(filepath.Join(s.dir, "audit.json"), &s.audits); err != nil {
		return err
	}
	return nil
}

func readJSONFile(path string, out any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

func writeJSONAtomic(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".dns-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *Store) saveAccountsLocked() error {
	return writeJSONAtomic(filepath.Join(s.dir, "accounts.json"), s.accounts)
}

func (s *Store) saveZonesLocked() error {
	return writeJSONAtomic(filepath.Join(s.dir, "zones.json"), s.zones)
}

func (s *Store) saveRecordsLocked() error {
	return writeJSONAtomic(filepath.Join(s.dir, "records.json"), s.recordsByZone)
}

func (s *Store) saveHostsLocked() error {
	return writeJSONAtomic(filepath.Join(s.dir, "hosts.json"), hostsFileData{
		CustomHosts:        s.customHosts,
		NodeExtraAddresses: s.nodeExtraAddresses,
	})
}

func (s *Store) saveLinksLocked() error {
	return writeJSONAtomic(filepath.Join(s.dir, "links.json"), s.links)
}

func (s *Store) saveAuditLocked() error {
	return writeJSONAtomic(filepath.Join(s.dir, "audit.json"), s.audits)
}

// --- Accounts ---

func (s *Store) ListAccounts() []AccountRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]AccountRecord, len(s.accounts))
	copy(out, s.accounts)
	return out
}

func (s *Store) GetAccount(id string) (AccountRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, a := range s.accounts {
		if a.ID == id {
			return a, true
		}
	}
	return AccountRecord{}, false
}

func (s *Store) PutAccount(acc AccountRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, existing := range s.accounts {
		if existing.ID == acc.ID {
			s.accounts[i] = acc
			return s.saveAccountsLocked()
		}
	}
	s.accounts = append(s.accounts, acc)
	return s.saveAccountsLocked()
}

func (s *Store) AccountNameExists(provider ProviderKind, name, excludeID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, a := range s.accounts {
		if a.ID == excludeID {
			continue
		}
		if a.Provider == provider && strings.ToLower(strings.TrimSpace(a.Name)) == lower {
			return true
		}
	}
	return false
}

func (s *Store) DeleteAccount(id string) (removedZones int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i, a := range s.accounts {
		if a.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return 0, nil
	}
	s.accounts = append(s.accounts[:idx], s.accounts[idx+1:]...)

	removedZoneIDs := make(map[string]bool)
	keptZones := s.zones[:0]
	for _, z := range s.zones {
		if z.AccountID == id {
			removedZoneIDs[z.ID] = true
			delete(s.recordsByZone, z.ID)
			removedZones++
		} else {
			keptZones = append(keptZones, z)
		}
	}
	s.zones = keptZones

	if len(removedZoneIDs) > 0 {
		keptLinks := s.links[:0]
		for _, l := range s.links {
			if !removedZoneIDs[l.ZoneID] {
				keptLinks = append(keptLinks, l)
			}
		}
		s.links = keptLinks
	}

	if err := s.saveAccountsLocked(); err != nil {
		return removedZones, err
	}
	if err := s.saveZonesLocked(); err != nil {
		return removedZones, err
	}
	if err := s.saveRecordsLocked(); err != nil {
		return removedZones, err
	}
	if err := s.saveLinksLocked(); err != nil {
		return removedZones, err
	}
	return removedZones, nil
}

// --- Zones ---

func (s *Store) ListZones(accountID string) []ZoneRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []ZoneRecord
	for _, z := range s.zones {
		if accountID == "" || z.AccountID == accountID {
			out = append(out, z)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Name < out[j].Name
	})
	return out
}

func (s *Store) GetZone(id string) (ZoneRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, z := range s.zones {
		if z.ID == id {
			return z, true
		}
	}
	return ZoneRecord{}, false
}

func (s *Store) UpsertZonesForAccount(accountID string, provider ProviderKind, raw []RawZone, syncedAt string) ([]ZoneRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	existingByName := make(map[string]ZoneRecord)
	for _, z := range s.zones {
		if z.AccountID == accountID {
			existingByName[NormalizeFQDN(z.Name)] = z
		}
	}

	seenNames := make(map[string]bool)
	var updatedForAccount []ZoneRecord
	for _, r := range raw {
		normName := NormalizeFQDN(r.Name)
		if normName == "" {
			continue
		}
		seenNames[normName] = true
		if ex, ok := existingByName[normName]; ok {
			ex.RemoteZoneID = r.RemoteZoneID
			ex.RecordCount = r.RecordCount
			ex.GradeTitle = r.GradeTitle
			ex.VipEndAt = r.VipEndAt
			ex.Status = r.Status
			ex.DefaultTTL = r.DefaultTTL
			updatedForAccount = append(updatedForAccount, ex)
		} else {
			updatedForAccount = append(updatedForAccount, ZoneRecord{
				ID:           NewID("zone"),
				AccountID:    accountID,
				Provider:     provider,
				Name:         normName,
				RemoteZoneID: r.RemoteZoneID,
				RecordCount:  r.RecordCount,
				GradeTitle:   r.GradeTitle,
				VipEndAt:     r.VipEndAt,
				Status:       r.Status,
				DefaultTTL:   r.DefaultTTL,
			})
		}
	}

	// Remove zones for this account that no longer exist on the cloud
	var nextZones []ZoneRecord
	removedZoneIDs := make(map[string]bool)
	for _, z := range s.zones {
		if z.AccountID != accountID {
			nextZones = append(nextZones, z)
			continue
		}
		if !seenNames[NormalizeFQDN(z.Name)] {
			removedZoneIDs[z.ID] = true
			delete(s.recordsByZone, z.ID)
		}
	}
	nextZones = append(nextZones, updatedForAccount...)
	s.zones = nextZones

	if len(removedZoneIDs) > 0 {
		keptLinks := s.links[:0]
		for _, l := range s.links {
			if !removedZoneIDs[l.ZoneID] {
				keptLinks = append(keptLinks, l)
			}
		}
		s.links = keptLinks
		_ = s.saveLinksLocked()
		_ = s.saveRecordsLocked()
	}

	if err := s.saveZonesLocked(); err != nil {
		return nil, err
	}
	return updatedForAccount, nil
}

func (s *Store) UpdateZoneMeta(zoneID string, recordCount int, lastSyncedAt string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.zones {
		if s.zones[i].ID == zoneID {
			s.zones[i].RecordCount = recordCount
			if lastSyncedAt != "" {
				s.zones[i].LastSyncedAt = lastSyncedAt
			}
			return s.saveZonesLocked()
		}
	}
	return nil
}

// --- Records Cache ---

func (s *Store) ListRecords(zoneID string) []CachedRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := s.recordsByZone[zoneID]
	out := make([]CachedRecord, len(list))
	copy(out, list)
	return out
}

func (s *Store) ListAllRecords() []CachedRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []CachedRecord
	for _, list := range s.recordsByZone {
		out = append(out, list...)
	}
	return out
}

func (s *Store) GetRecord(zoneID, remoteID string) (CachedRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.recordsByZone[zoneID] {
		if r.RemoteRecordID == remoteID {
			return r, true
		}
	}
	return CachedRecord{}, false
}

func (s *Store) ReplaceZoneRecords(zoneID string, records []CachedRecord, syncedAt string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]CachedRecord, len(records))
	copy(cp, records)
	s.recordsByZone[zoneID] = cp
	for i := range s.zones {
		if s.zones[i].ID == zoneID {
			s.zones[i].RecordCount = len(cp)
			s.zones[i].LastSyncedAt = syncedAt
			break
		}
	}
	if err := s.saveRecordsLocked(); err != nil {
		return err
	}
	return s.saveZonesLocked()
}

func (s *Store) UpsertRecord(rec CachedRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.recordsByZone[rec.ZoneID]
	found := false
	for i := range list {
		if list[i].RemoteRecordID == rec.RemoteRecordID {
			if rec.ID == "" {
				rec.ID = list[i].ID
			}
			list[i] = rec
			found = true
			break
		}
	}
	if !found {
		if rec.ID == "" {
			rec.ID = NewID("rec")
		}
		list = append(list, rec)
	}
	s.recordsByZone[rec.ZoneID] = list
	for i := range s.zones {
		if s.zones[i].ID == rec.ZoneID {
			s.zones[i].RecordCount = len(list)
			break
		}
	}
	if err := s.saveRecordsLocked(); err != nil {
		return err
	}
	return s.saveZonesLocked()
}

func (s *Store) DeleteRecord(zoneID, remoteID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.recordsByZone[zoneID]
	next := list[:0]
	for _, r := range list {
		if r.RemoteRecordID != remoteID {
			next = append(next, r)
		}
	}
	s.recordsByZone[zoneID] = next
	for i := range s.zones {
		if s.zones[i].ID == zoneID {
			s.zones[i].RecordCount = len(next)
			break
		}
	}
	if err := s.saveRecordsLocked(); err != nil {
		return err
	}
	return s.saveZonesLocked()
}

// --- Custom Hosts & Node Extra Addresses ---

func (s *Store) ListCustomHosts() []CustomHost {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]CustomHost, len(s.customHosts))
	for i, h := range s.customHosts {
		cp := h
		cp.Tags = append([]string(nil), h.Tags...)
		cp.Addresses = append([]HostAddress(nil), h.Addresses...)
		out[i] = cp
	}
	return out
}

func (s *Store) GetCustomHost(id string) (CustomHost, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, h := range s.customHosts {
		if h.ID == id {
			cp := h
			cp.Tags = append([]string(nil), h.Tags...)
			cp.Addresses = append([]HostAddress(nil), h.Addresses...)
			return cp, true
		}
	}
	return CustomHost{}, false
}

func (s *Store) CustomHostNameExists(name, excludeID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	lower := strings.ToLower(strings.TrimSpace(name))
	for _, h := range s.customHosts {
		if h.ID == excludeID {
			continue
		}
		if strings.ToLower(strings.TrimSpace(h.Name)) == lower {
			return true
		}
	}
	return false
}

func (s *Store) PutCustomHost(host CustomHost) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.customHosts {
		if s.customHosts[i].ID == host.ID {
			s.customHosts[i] = host
			return s.saveHostsLocked()
		}
	}
	s.customHosts = append(s.customHosts, host)
	return s.saveHostsLocked()
}

func (s *Store) DeleteCustomHost(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i, h := range s.customHosts {
		if h.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return nil
	}
	s.customHosts = append(s.customHosts[:idx], s.customHosts[idx+1:]...)

	keptLinks := s.links[:0]
	for _, l := range s.links {
		if !(l.HostSource == HostSourceCustom && l.HostID == id) {
			keptLinks = append(keptLinks, l)
		}
	}
	s.links = keptLinks
	if err := s.saveHostsLocked(); err != nil {
		return err
	}
	return s.saveLinksLocked()
}

func (s *Store) GetNodeExtraAddresses(nodeID string) []HostAddress {
	s.mu.RLock()
	defer s.mu.RUnlock()
	list := s.nodeExtraAddresses[nodeID]
	out := make([]HostAddress, len(list))
	copy(out, list)
	return out
}

func (s *Store) SetNodeExtraAddresses(nodeID string, addrs []HostAddress) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(addrs) == 0 {
		delete(s.nodeExtraAddresses, nodeID)
	} else {
		cp := make([]HostAddress, len(addrs))
		copy(cp, addrs)
		s.nodeExtraAddresses[nodeID] = cp
	}
	return s.saveHostsLocked()
}

// --- Links ---

func (s *Store) ListLinks() []RecordHostLink {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]RecordHostLink, len(s.links))
	copy(out, s.links)
	return out
}

func (s *Store) UpsertLink(link RecordHostLink) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.links {
		if s.links[i].ZoneID == link.ZoneID && s.links[i].RemoteRecordID == link.RemoteRecordID {
			if link.ID == "" {
				link.ID = s.links[i].ID
			}
			s.links[i] = link
			return s.saveLinksLocked()
		}
	}
	if link.ID == "" {
		link.ID = NewID("lnk")
	}
	s.links = append(s.links, link)
	return s.saveLinksLocked()
}

func (s *Store) SaveLinks(links []RecordHostLink) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]RecordHostLink, len(links))
	copy(cp, links)
	s.links = cp
	return s.saveLinksLocked()
}

func (s *Store) DeleteLink(zoneID, remoteRecordID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.links[:0]
	for _, l := range s.links {
		if !(l.ZoneID == zoneID && l.RemoteRecordID == remoteRecordID) {
			next = append(next, l)
		}
	}
	s.links = next
	return s.saveLinksLocked()
}

func (s *Store) DeleteLinksByAddress(addressID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.links[:0]
	for _, l := range s.links {
		if l.HostAddressID != addressID {
			next = append(next, l)
		}
	}
	s.links = next
	return s.saveLinksLocked()
}

// --- Audit ---

func (s *Store) AppendAudit(entry AuditEntry) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry.ID == "" {
		entry.ID = NewID("aud")
	}
	s.audits = append([]AuditEntry{entry}, s.audits...)
	if len(s.audits) > maxAuditEntries {
		s.audits = s.audits[:maxAuditEntries]
	}
	return s.saveAuditLocked()
}

func (s *Store) ListAudit(zoneID, accountID string, page, pageSize int) ([]AuditEntry, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var filtered []AuditEntry
	for _, a := range s.audits {
		if zoneID != "" && a.ZoneID != zoneID {
			continue
		}
		if accountID != "" && a.AccountID != accountID {
			continue
		}
		filtered = append(filtered, a)
	}
	total := len(filtered)
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 50
	}
	start := (page - 1) * pageSize
	if start >= total {
		return []AuditEntry{}, total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	out := make([]AuditEntry, end-start)
	copy(out, filtered[start:end])
	return out, total
}
