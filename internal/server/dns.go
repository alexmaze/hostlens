package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"hostlens/internal/dns"
)

func (s *Server) registerDNSRoutes(mux *http.ServeMux) {
	// Accounts
	mux.HandleFunc("GET /api/dns/accounts", s.handleDNSListAccounts)
	mux.HandleFunc("POST /api/dns/accounts", s.handleDNSCreateAccount)
	mux.HandleFunc("PATCH /api/dns/accounts/{id}", s.handleDNSPatchAccount)
	mux.HandleFunc("DELETE /api/dns/accounts/{id}", s.handleDNSDeleteAccount)
	mux.HandleFunc("POST /api/dns/accounts/{id}/verify", s.handleDNSVerifyAccount)

	// Zones & Records
	mux.HandleFunc("GET /api/dns/zones", s.handleDNSListZones)
	mux.HandleFunc("POST /api/dns/zones/sync", s.handleDNSSyncZones)
	mux.HandleFunc("GET /api/dns/zones/{id}/records", s.handleDNSZoneRecords)
	mux.HandleFunc("POST /api/dns/zones/{id}/records", s.handleDNSCreateRecord)
	mux.HandleFunc("PATCH /api/dns/zones/{id}/records/{rid}", s.handleDNSUpdateRecord)
	mux.HandleFunc("DELETE /api/dns/zones/{id}/records/{rid}", s.handleDNSDeleteRecord)
	mux.HandleFunc("POST /api/dns/zones/{id}/records/{rid}/status", s.handleDNSToggleRecordStatus)
	mux.HandleFunc("GET /api/dns/zones/{id}/records/{rid}/dependents", s.handleDNSRecordDependents)
	mux.HandleFunc("GET /api/dns/zones/{id}/lines", s.handleDNSZoneLines)
	mux.HandleFunc("GET /api/dns/zones/{id}/record-types", s.handleDNSZoneRecordTypes)
	mux.HandleFunc("POST /api/dns/https-check", s.handleDNSHttpsCheck)

	// Unified Hosts (HostLens Nodes + Custom External Hosts)
	mux.HandleFunc("GET /api/dns/hosts", s.handleDNSListHosts)
	mux.HandleFunc("POST /api/dns/hosts", s.handleDNSCreateHost)
	mux.HandleFunc("GET /api/dns/hosts/lookup", s.handleDNSLookupHost)
	mux.HandleFunc("POST /api/dns/hosts/import", s.handleDNSPreviewHostImport)
	mux.HandleFunc("POST /api/dns/hosts/import/confirm", s.handleDNSConfirmHostImport)
	mux.HandleFunc("GET /api/dns/hosts/{id}", s.handleDNSGetHost)
	mux.HandleFunc("PATCH /api/dns/hosts/{id}", s.handleDNSPatchHost)
	mux.HandleFunc("DELETE /api/dns/hosts/{id}", s.handleDNSDeleteHost)
	mux.HandleFunc("GET /api/dns/hosts/{id}/records", s.handleDNSHostUsage)
	mux.HandleFunc("POST /api/dns/hosts/{id}/addresses", s.handleDNSAddHostAddress)
	mux.HandleFunc("DELETE /api/dns/hosts/{id}/addresses/{aid}", s.handleDNSRemoveHostAddress)
	mux.HandleFunc("POST /api/dns/hosts/{id}/addresses/{aid}/plan", s.handleDNSPlanRollout)
	mux.HandleFunc("POST /api/dns/hosts/{id}/addresses/{aid}/apply", s.handleDNSApplyRollout)

	// Host matching
	mux.HandleFunc("GET /api/dns/host-links/suggestions", s.handleDNSHostMatchSuggestions)
	mux.HandleFunc("POST /api/dns/host-links/bind", s.handleDNSBindHostMatches)

	// Search, Audit, Caddy Linkage, CNAME Targets
	mux.HandleFunc("GET /api/dns/search", s.handleDNSSearch)
	mux.HandleFunc("GET /api/dns/audit", s.handleDNSAudit)
	mux.HandleFunc("POST /api/dns/resolutions", s.handleDNSResolutions)
	mux.HandleFunc("GET /api/dns/targets", s.handleDNSTargets)
}

func (s *Server) ensureDNS(w http.ResponseWriter) bool {
	if s.dns == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"error":   "DNS 模块未初始化",
			"code":    "DNS_UNAVAILABLE",
			"message": "DNS 模块未初始化",
		})
		return false
	}
	return true
}

func writeDNSError(w http.ResponseWriter, err error) {
	if apiErr, ok := err.(*dns.APIError); ok {
		status := apiErr.HTTPStatus
		if status <= 0 {
			status = http.StatusInternalServerError
		}
		writeJSON(w, status, map[string]any{
			"error":        apiErr.Message,
			"code":         apiErr.Code,
			"message":      apiErr.Message,
			"providerCode": apiErr.ProviderCode,
			"requestId":    apiErr.RequestID,
			"retryable":    apiErr.Retryable,
		})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{
		"error":   err.Error(),
		"code":    "INTERNAL_ERROR",
		"message": err.Error(),
	})
}

func decodeDNSBody(r *http.Request, out any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2<<20))
	if err := dec.Decode(out); err != nil {
		return dns.NewAPIError(http.StatusBadRequest, "INVALID_JSON", "请求体不是合法的 JSON")
	}
	return nil
}

func queryFlag(r *http.Request, key string) bool {
	v := r.URL.Query().Get(key)
	return v == "1" || strings.EqualFold(v, "true")
}

// --- Account Handlers ---

func (s *Server) handleDNSListAccounts(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data":           s.dns.ListAccounts(),
		"globalReadonly": s.dns.GlobalReadonly(),
	})
}

func (s *Server) handleDNSCreateAccount(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var in dns.CreateAccountInput
	if err := decodeDNSBody(r, &in); err != nil {
		writeDNSError(w, err)
		return
	}
	acc, err := s.dns.CreateAccount(r.Context(), in)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": acc})
}

func (s *Server) handleDNSPatchAccount(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var in dns.PatchAccountInput
	if err := decodeDNSBody(r, &in); err != nil {
		writeDNSError(w, err)
		return
	}
	acc, err := s.dns.PatchAccount(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": acc})
}

func (s *Server) handleDNSDeleteAccount(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	removedZones, err := s.dns.DeleteAccount(r.PathValue("id"))
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"deleted": true, "removedZones": removedZones}})
}

func (s *Server) handleDNSVerifyAccount(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	acc, err := s.dns.VerifyAccount(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": acc})
}

// --- Zone & Record Handlers ---

func (s *Server) handleDNSListZones(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	if queryFlag(r, "refresh") {
		_ = s.dns.SyncAllZones(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": s.dns.ListZones(r.URL.Query().Get("accountId")),
	})
}

func (s *Server) handleDNSSyncZones(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	res := s.dns.SyncAllZones(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"data": res})
}

func (s *Server) handleDNSZoneRecords(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	res, err := s.dns.LoadZoneRecords(r.Context(), r.PathValue("id"), queryFlag(r, "refresh"))
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": res})
}

func (s *Server) handleDNSCreateRecord(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var in dns.RecordInput
	if err := decodeDNSBody(r, &in); err != nil {
		writeDNSError(w, err)
		return
	}
	rec, err := s.dns.CreateRecord(r.Context(), r.PathValue("id"), in)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": rec})
}

func (s *Server) handleDNSUpdateRecord(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var in dns.RecordInput
	if err := decodeDNSBody(r, &in); err != nil {
		writeDNSError(w, err)
		return
	}
	rec, err := s.dns.UpdateRecord(r.Context(), r.PathValue("id"), r.PathValue("rid"), in)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": rec})
}

func (s *Server) handleDNSDeleteRecord(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	if err := s.dns.DeleteRecord(r.Context(), r.PathValue("id"), r.PathValue("rid"), queryFlag(r, "force")); err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"deleted": true}})
}

func (s *Server) handleDNSToggleRecordStatus(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var body struct {
		Status dns.RecordStatus `json:"status"`
	}
	if err := decodeDNSBody(r, &body); err != nil {
		writeDNSError(w, err)
		return
	}
	rec, err := s.dns.ToggleRecordStatus(r.Context(), r.PathValue("id"), r.PathValue("rid"), body.Status)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": rec})
}

func (s *Server) handleDNSRecordDependents(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"data": s.dns.RecordDependents(r.PathValue("id"), r.PathValue("rid")),
	})
}

func (s *Server) handleDNSZoneLines(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	lines, err := s.dns.ZoneLines(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": lines})
}

func (s *Server) handleDNSZoneRecordTypes(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	types, err := s.dns.ZoneRecordTypes(r.Context(), r.PathValue("id"))
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": types})
}

func (s *Server) handleDNSHttpsCheck(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var body struct {
		Domain string `json:"domain"`
	}
	if err := decodeDNSBody(r, &body); err != nil {
		writeDNSError(w, err)
		return
	}
	res := dns.CheckHTTPSDomain(r.Context(), body.Domain, 6*time.Second)
	writeJSON(w, http.StatusOK, map[string]any{"data": res})
}

// --- Host Handlers ---

func (s *Server) handleDNSListHosts(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	q := r.URL.Query()
	writeJSON(w, http.StatusOK, map[string]any{
		"data": s.dns.ListHosts(q.Get("q"), q.Get("tag"), q.Get("source"), q.Get("status")),
	})
}

func (s *Server) handleDNSCreateHost(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var in dns.CreateHostInput
	if err := decodeDNSBody(r, &in); err != nil {
		writeDNSError(w, err)
		return
	}
	host, err := s.dns.CreateCustomHost(in)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": host})
}

func (s *Server) handleDNSLookupHost(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	ip := r.URL.Query().Get("ip")
	if strings.TrimSpace(ip) == "" {
		writeDNSError(w, dns.NewAPIError(http.StatusUnprocessableEntity, "VALIDATION_ERROR", "缺少 ip 参数"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": s.dns.LookupHostByIP(ip)})
}

func (s *Server) handleDNSPreviewHostImport(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := decodeDNSBody(r, &body); err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": s.dns.PreviewHostImport(body.Text)})
}

func (s *Server) handleDNSConfirmHostImport(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := decodeDNSBody(r, &body); err != nil {
		writeDNSError(w, err)
		return
	}
	res, err := s.dns.ConfirmHostImport(body.Text)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": res})
}

func (s *Server) handleDNSGetHost(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	host, err := s.dns.GetHost(r.PathValue("id"))
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": host})
}

func (s *Server) handleDNSPatchHost(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var in dns.PatchHostInput
	if err := decodeDNSBody(r, &in); err != nil {
		writeDNSError(w, err)
		return
	}
	host, err := s.dns.PatchCustomHost(r.PathValue("id"), in)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": host})
}

func (s *Server) handleDNSDeleteHost(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	if err := s.dns.DeleteCustomHost(r.PathValue("id"), queryFlag(r, "force")); err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"deleted": true}})
}

func (s *Server) handleDNSHostUsage(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": s.dns.HostUsage(r.PathValue("id"))})
}

func (s *Server) handleDNSAddHostAddress(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var in dns.HostAddressInput
	if err := decodeDNSBody(r, &in); err != nil {
		writeDNSError(w, err)
		return
	}
	host, err := s.dns.AddHostAddress(r.PathValue("id"), in)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": host})
}

func (s *Server) handleDNSRemoveHostAddress(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	host, err := s.dns.RemoveHostAddress(r.PathValue("id"), r.PathValue("aid"))
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": host})
}

func (s *Server) handleDNSPlanRollout(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var body struct {
		NewIP string `json:"newIp"`
	}
	if err := decodeDNSBody(r, &body); err != nil {
		writeDNSError(w, err)
		return
	}
	plan, err := s.dns.PlanAddressChange(r.PathValue("id"), r.PathValue("aid"), body.NewIP)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": plan})
}

func (s *Server) handleDNSApplyRollout(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var body struct {
		NewIP         string `json:"newIp"`
		ExpectedCount int    `json:"expectedCount"`
	}
	body.ExpectedCount = -1
	if err := decodeDNSBody(r, &body); err != nil {
		writeDNSError(w, err)
		return
	}
	res, err := s.dns.ApplyAddressChange(r.Context(), r.PathValue("id"), r.PathValue("aid"), body.NewIP, body.ExpectedCount)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": res})
}

// --- Host Matching, Search, Audit, Resolutions ---

func (s *Server) handleDNSHostMatchSuggestions(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": s.dns.HostMatchSuggestions()})
}

func (s *Server) handleDNSBindHostMatches(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var body struct {
		Items []dns.BindMatchItem `json:"items"`
	}
	if err := decodeDNSBody(r, &body); err != nil {
		writeDNSError(w, err)
		return
	}
	bound, err := s.dns.BindHostMatches(body.Items)
	if err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": map[string]any{"bound": bound}})
}

func (s *Server) handleDNSSearch(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": s.dns.Search(r.URL.Query().Get("q"))})
}

func (s *Server) handleDNSAudit(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("pageSize"))
	if page <= 0 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	items, total := s.dns.ListAudit(q.Get("zoneId"), q.Get("accountId"), page, pageSize)
	writeJSON(w, http.StatusOK, map[string]any{
		"data": map[string]any{
			"items":    items,
			"total":    total,
			"page":     page,
			"pageSize": pageSize,
		},
	})
}

func (s *Server) handleDNSResolutions(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	var body struct {
		Domains []string `json:"domains"`
	}
	if err := decodeDNSBody(r, &body); err != nil {
		writeDNSError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": s.dns.DomainResolutions(body.Domains)})
}

func (s *Server) handleDNSTargets(w http.ResponseWriter, r *http.Request) {
	if !s.ensureDNS(w) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": s.dns.ListCnameTargets()})
}
