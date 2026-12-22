package dns

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"hostlens/internal/collector"
	"hostlens/internal/config"
	"hostlens/internal/node"
)

func TestSecretBoxEncryptDecrypt(t *testing.T) {
	dir := t.TempDir()
	box, err := LoadSecretBox("", dir)
	if err != nil {
		t.Fatalf("LoadSecretBox: %v", err)
	}
	sealed, err := box.Encrypt("my-super-secret", "acc_1:LTAI1234567890")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	// Reload from persisted master.key
	box2, err := LoadSecretBox("", dir)
	if err != nil {
		t.Fatalf("Reload SecretBox: %v", err)
	}
	plain, err := box2.Decrypt(sealed, "acc_1:LTAI1234567890")
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if plain != "my-super-secret" {
		t.Fatalf("expected my-super-secret, got %q", plain)
	}
	if _, err := box2.Decrypt(sealed, "wrong:aad"); err == nil {
		t.Fatal("expected AAD mismatch to fail")
	}

	if got := MaskAccessKey("LTAI5tABCDEF1234"); got != "LTAI****1234" {
		t.Fatalf("unexpected mask: %s", got)
	}
	if got := RedactSecrets("err LTAI5tABCDEF1234 and AKID9876543210"); strings.Contains(got, "ABCDEF") || strings.Contains(got, "987654") {
		t.Fatalf("secret not redacted: %s", got)
	}
}

func TestIPAndImportParsing(t *testing.T) {
	ip, ver, ok := NormalizeIP(" 2408:0000::0001 ")
	if !ok || ver != 6 || ip != "2408::1" {
		t.Fatalf("unexpected IPv6 norm: %s v%d ok=%v", ip, ver, ok)
	}
	if FQDNOf("Example.COM.", "@") != "example.com" {
		t.Fatalf("FQDNOf root failed")
	}
	if FQDNOf("example.com", "api") != "api.example.com" {
		t.Fatalf("FQDNOf sub failed")
	}
	rows := ParseHostImportText("web-01 1.2.3.4,2408::1 #prod,hk 主节点\nbad-line\n")
	if len(rows) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(rows))
	}
	if rows[0].Action != "create" || len(rows[0].IPs) != 2 || len(rows[0].Tags) != 2 {
		t.Fatalf("unexpected first row: %+v", rows[0])
	}
	if rows[1].Action != "error" {
		t.Fatalf("expected error on second row: %+v", rows[1])
	}
}

func TestAliyunProviderMockHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("ParseForm: %v", err)
		}
		action := r.Form.Get("Action")
		if r.Form.Get("Signature") == "" {
			t.Errorf("missing Signature for action %s", action)
		}
		w.Header().Set("Content-Type", "application/json")
		switch action {
		case "DescribeDomains":
			_, _ = w.Write([]byte(`{"RequestId":"req-1","TotalCount":1,"Domains":{"Domain":[{"DomainName":"example.com","DomainId":"dom-1","RecordCount":1,"VersionName":"免费版"}]}}`))
		case "DescribeDomainRecords":
			_, _ = w.Write([]byte(`{"RequestId":"req-2","TotalCount":1,"DomainRecords":{"Record":[{"RecordId":"1001","RR":"www","Type":"A","Value":"1.2.3.4","TTL":600,"Line":"default","Status":"ENABLE"}]}}`))
		default:
			_, _ = w.Write([]byte(`{"RequestId":"req-x"}`))
		}
	}))
	defer srv.Close()

	p := NewAliyunProvider("acc_1", Credentials{AccessKeyID: "LTAI_TEST", AccessKeySecret: "SECRET"}, 50)
	p.endpoint = srv.URL

	zones, err := p.ListZones(context.Background())
	if err != nil || len(zones) != 1 || zones[0].Name != "example.com" {
		t.Fatalf("ListZones failed: %v %+v", err, zones)
	}
	recs, err := p.ListRecords(context.Background(), ZoneRef{Name: "example.com"})
	if err != nil || len(recs) != 1 || recs[0].RemoteID != "1001" || recs[0].Value != "1.2.3.4" {
		t.Fatalf("ListRecords failed: %v %+v", err, recs)
	}
}

func TestTencentProviderMockHTTP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "TC3-HMAC-SHA256 Credential=AKID_TEST/") {
			t.Errorf("bad TC3 auth header: %s", r.Header.Get("Authorization"))
		}
		action := r.Header.Get("X-TC-Action")
		w.Header().Set("Content-Type", "application/json")
		switch action {
		case "DescribeDomainList":
			_, _ = w.Write([]byte(`{"Response":{"RequestId":"tx-1","DomainCountInfo":{"AllTotal":1},"DomainList":[{"DomainId":99,"Name":"demo.cn","RecordCount":1,"Status":"ENABLE"}]}}`))
		case "DescribeRecordList":
			_, _ = w.Write([]byte(`{"Response":{"RequestId":"tx-2","RecordCountInfo":{"TotalCount":1},"RecordList":[{"RecordId":2001,"Name":"api","Type":"A","Value":"5.6.7.8","TTL":600,"Line":"默认","Status":"ENABLE"}]}}`))
		default:
			_, _ = w.Write([]byte(`{"Response":{"RequestId":"tx-x"}}`))
		}
	}))
	defer srv.Close()

	p := NewTencentProvider("acc_2", Credentials{AccessKeyID: "AKID_TEST", AccessKeySecret: "TX_SECRET"}, 50)
	p.endpoint = srv.URL

	zones, err := p.ListZones(context.Background())
	if err != nil || len(zones) != 1 || zones[0].Name != "demo.cn" {
		t.Fatalf("ListZones failed: %v %+v", err, zones)
	}
	recs, err := p.ListRecords(context.Background(), ZoneRef{Name: "demo.cn"})
	if err != nil || len(recs) != 1 || recs[0].RemoteID != "2001" || recs[0].Value != "5.6.7.8" {
		t.Fatalf("ListRecords failed: %v %+v", err, recs)
	}
}

type mockProvider struct {
	zones   []RawZone
	records map[string][]RawRecord
}

func (m *mockProvider) Kind() ProviderKind           { return ProviderAliyun }
func (m *mockProvider) Capabilities() ProviderCaps   { return ProviderCaps{Remark: true, LineList: true} }
func (m *mockProvider) Verify(context.Context) error { return nil }
func (m *mockProvider) ListZones(context.Context) ([]RawZone, error) {
	return m.zones, nil
}
func (m *mockProvider) ListRecords(_ context.Context, z ZoneRef) ([]RawRecord, error) {
	return m.records[z.Name], nil
}
func (m *mockProvider) GetRecord(_ context.Context, z ZoneRef, rid string) (RawRecord, error) {
	for _, r := range m.records[z.Name] {
		if r.RemoteID == rid {
			return r, nil
		}
	}
	return RawRecord{}, NewAPIError(404, "NOT_FOUND", "not found")
}
func (m *mockProvider) CreateRecord(_ context.Context, z ZoneRef, in RecordInput) (RawRecord, string, error) {
	r := RawRecord{
		RemoteID: "r_" + in.Name,
		Name:     in.Name,
		Type:     in.Type,
		Value:    in.Value,
		TTL:      in.TTL,
		Line:     "default",
		Status:   RecordStatusEnable,
	}
	m.records[z.Name] = append(m.records[z.Name], r)
	return r, "req-create", nil
}
func (m *mockProvider) UpdateRecord(_ context.Context, z ZoneRef, rid string, in RecordInput) (RawRecord, string, error) {
	list := m.records[z.Name]
	for i := range list {
		if list[i].RemoteID == rid {
			list[i].Value = in.Value
			list[i].Name = in.Name
			m.records[z.Name] = list
			return list[i], "req-upd", nil
		}
	}
	return RawRecord{}, "", NewAPIError(404, "NOT_FOUND", "not found")
}
func (m *mockProvider) DeleteRecord(_ context.Context, z ZoneRef, rid string) (string, error) {
	return "req-del", nil
}
func (m *mockProvider) SetStatus(_ context.Context, z ZoneRef, rid string, st RecordStatus) (string, error) {
	return "req-st", nil
}
func (m *mockProvider) ListLines(context.Context, ZoneRef) ([]LineOption, error) {
	return []LineOption{{Code: "default", Label: "默认"}}, nil
}
func (m *mockProvider) ListRecordTypes(context.Context, ZoneRef) ([]string, error) {
	return []string{"A", "AAAA", "CNAME"}, nil
}

func TestServiceUnifiedHostsDriftAndRollout(t *testing.T) {
	nodeIP := "10.10.10.1"
	nodeProvider := func() []node.NodeView {
		return []node.NodeView{
			{
				ID:     "hk-01",
				Name:   "HK Server",
				Online: true,
				Host: &collector.HostInfo{
					PublicIP: nodeIP,
					LocalIPs: []string{"192.168.1.5"},
				},
			},
		}
	}

	svc, err := NewService(t.TempDir(), config.DNSConfig{}, nodeProvider)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	mp := &mockProvider{
		zones:   []RawZone{{Name: "example.com", RemoteZoneID: "z1"}},
		records: map[string][]RawRecord{"example.com": {}},
	}
	svc.providerFactory = func(AccountRecord, Credentials) (Provider, error) { return mp, nil }

	ctx := context.Background()
	_, err = svc.CreateAccount(ctx, CreateAccountInput{
		Provider:        ProviderAliyun,
		Name:            "test-ali",
		AccessKeyID:     "LTAI12345678",
		AccessKeySecret: "secret",
	})
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	zones := svc.ListZones("")
	if len(zones) != 1 {
		t.Fatalf("expected 1 zone, got %d", len(zones))
	}

	// Verify HostLens node appears in unified hosts
	hosts := svc.ListHosts("", "", "node", "")
	if len(hosts) != 1 || hosts[0].ID != "node:hk-01" {
		t.Fatalf("unexpected node hosts: %+v", hosts)
	}
	pubAddrID := hosts[0].Addresses[0].ID

	// Create A record bound to HostLens node public IP
	rec, err := svc.CreateRecord(ctx, zones[0].ID, RecordInput{
		Name:          "app",
		Type:          "A",
		TTL:           600,
		HostAddressID: &pubAddrID,
	})
	if err != nil {
		t.Fatalf("CreateRecord: %v", err)
	}
	if rec.Value != "10.10.10.1" || rec.Host == nil || rec.Host.Drift != DriftNone {
		t.Fatalf("unexpected created record: %+v", rec)
	}

	// Simulate node public IP changing -> drift must be detected
	nodeIP = "10.10.10.2"
	zr, err := svc.LoadZoneRecords(ctx, zones[0].ID, false)
	if err != nil {
		t.Fatalf("LoadZoneRecords: %v", err)
	}
	if zr.DriftCount != 1 || zr.Records[0].Host.Drift != DriftValueChanged {
		b, _ := json.Marshal(zr)
		t.Fatalf("expected drift=VALUE_CHANGED, got %s", string(b))
	}

	// Plan & Apply rollout to sync drifted record to new node IP
	plan, err := svc.PlanAddressChange("node:hk-01", pubAddrID, "")
	if err != nil || plan.AffectedCount != 1 || plan.NewIP != "10.10.10.2" {
		t.Fatalf("unexpected rollout plan: err=%v plan=%+v", err, plan)
	}
	res, err := svc.ApplyAddressChange(ctx, "node:hk-01", pubAddrID, plan.NewIP, plan.AffectedCount)
	if err != nil || res.Succeeded != 1 || res.Failed != 0 {
		t.Fatalf("unexpected rollout result: err=%v res=%+v", err, res)
	}

	// Verify drift is cleared
	zr2, _ := svc.LoadZoneRecords(ctx, zones[0].ID, false)
	if zr2.DriftCount != 0 || zr2.Records[0].Value != "10.10.10.2" {
		t.Fatalf("expected drift cleared after rollout, got %+v", zr2)
	}

	// Verify Caddy domain resolution lookup
	resMap := svc.DomainResolutions([]string{"app.example.com"})
	if info, ok := resMap["app.example.com"]; !ok || len(info.Records) != 1 {
		t.Fatalf("expected DomainResolutions match, got %+v", resMap)
	}

	// Verify CNAME targets list includes app.example.com with bound host summary
	targets := svc.ListCnameTargets()
	if len(targets) != 1 || targets[0].FQDN != "app.example.com" || !strings.Contains(targets[0].Summary, "HK Server") {
		t.Fatalf("unexpected ListCnameTargets: %+v", targets)
	}
}
