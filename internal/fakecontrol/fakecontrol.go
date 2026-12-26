package fakecontrol

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
)

type Server struct {
	URL string

	t        testing.TB
	mu       sync.Mutex
	sessions map[string]*record
	changed  chan struct{}
	relay    string
	before   func(r *http.Request)
	failures map[string]string

	clientsTooOld   bool
	dropConnections func()
}

type record struct {
	sess    controlplane.Session
	secrets map[string]string
	events  []controlplane.Event
	nextID  int
	knocks  map[string]string
	pending []controlplane.Member
	decided map[string]controlplane.RedeemResult
}

func Start(t testing.TB) *Server {
	t.Helper()
	s := &Server{t: t, sessions: map[string]*record{}, changed: make(chan struct{}), failures: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("POST /v1/sessions", s.claim)
	mux.HandleFunc("GET /v1/sessions/{pin}", s.member(s.getSession))
	mux.HandleFunc("POST /v1/sessions/{pin}/redeem", s.redeem)
	mux.HandleFunc("GET /v1/sessions/{pin}/pending", s.member(s.pending))
	mux.HandleFunc("PUT /v1/sessions/{pin}/members/{id}/decision", s.member(s.decide))
	mux.HandleFunc("POST /v1/sessions/{pin}/members", s.member(s.addMember))
	mux.HandleFunc("PUT /v1/sessions/{pin}/members/{id}", s.self(s.heartbeat))
	mux.HandleFunc("DELETE /v1/sessions/{pin}/members/{id}", s.self(s.leave))
	mux.HandleFunc("POST /v1/sessions/{pin}/members/{id}/sync", s.self(s.memberSync))
	mux.HandleFunc("PUT /v1/sessions/{pin}/endpoints/{kind}", s.member(s.putEndpoint))
	mux.HandleFunc("DELETE /v1/sessions/{pin}/endpoints/{kind}", s.member(s.clearEndpoint))
	mux.HandleFunc("PUT /v1/sessions/{pin}/leases/{service}", s.member(s.claimLease))
	mux.HandleFunc("POST /v1/sessions/{pin}/leases/{service}/{action}", s.member(s.leaseAction))
	mux.HandleFunc("DELETE /v1/sessions/{pin}/leases/{service}", s.member(s.releaseLease))
	mux.HandleFunc("PUT /v1/sessions/{pin}/convergence", s.member(s.putConvergence))
	mux.HandleFunc("PUT /v1/sessions/{pin}/conductor", s.member(s.putConductor))
	mux.HandleFunc("POST /v1/sessions/{pin}/cutover", s.member(s.cutover))
	mux.HandleFunc("POST /v1/sessions/{pin}/end", s.member(s.end))
	mux.HandleFunc("POST /v1/sessions/{pin}/events", s.member(s.postEvent))
	mux.HandleFunc("GET /v1/sessions/{pin}/events", s.member(s.events))
	mux.HandleFunc("POST /v1/sessions/{pin}/box/boot-failed", s.member(s.boxBootFailed))
	mux.HandleFunc("/", s.unhandled)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		before, tooOld := s.before, s.clientsTooOld
		s.mu.Unlock()
		if before != nil {
			before(r)
		}
		if tooOld && r.URL.Path != "/healthz" {
			http.Error(w, "club is too old for this control plane", http.StatusUpgradeRequired)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	s.dropConnections = srv.CloseClientConnections
	t.Cleanup(srv.Close)
	t.Cleanup(s.wake)
	s.URL = srv.URL
	return s
}

// UseRelay gives sessions created from now on a session network, so their git
// is served at a club:// address.
func (s *Server) UseRelay() {
	s.t.Helper()
	relay := sessionnet.NewRelay()
	relay.AllowUnauthenticated = true
	if err := relay.Start("127.0.0.1:0"); err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { _ = relay.Close() })
	s.mu.Lock()
	defer s.mu.Unlock()
	s.relay = relay.URL()
}

// RefuseClientsAsTooOld is a deploy that raised the minimum version: every
// open connection drops, and every request from now on is answered 426.
func (s *Server) RefuseClientsAsTooOld() {
	s.mu.Lock()
	s.clientsTooOld = true
	s.mu.Unlock()
	s.dropConnections()
}

// Before runs fn ahead of every request, which waits for it.
func (s *Server) Before(fn func(r *http.Request)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.before = fn
}

func (s *Server) InviteBox(pin string) (memberID, secret string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, secret := s.sessions[pin].addMember("box", controlplane.RoleBox, "box")
	return m.ID, secret
}

func (s *Server) BoxBootFailure(pin string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.failures[pin]
}

func (s *Server) boxBootFailed(w http.ResponseWriter, r *http.Request, rec *record, _ string) {
	var f controlplane.BoxBootFailure
	if !readJSON(w, r, &f) {
		return
	}
	s.failures[rec.sess.PIN] = f.Reason
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) Session(pin string) (controlplane.Session, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.sessions[pin]
	if r == nil {
		return controlplane.Session{}, false
	}
	return r.view(), true
}

func (s *Server) wake() {
	s.mu.Lock()
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
}

func (s *Server) unhandled(w http.ResponseWriter, r *http.Request) {
	s.t.Errorf("fakecontrol: the client called %s %s, which the fake does not serve", r.Method, r.URL.Path)
	http.Error(w, "not served by fakecontrol", http.StatusNotImplemented)
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, controlplane.Health{OK: true, DB: "ok", Boxes: controlplane.BoxesOff})
}

func (r *record) live() bool {
	return r.sess.Status != controlplane.StatusEnded
}

func (r *record) view() controlplane.Session {
	out := r.sess
	out.Members = make([]controlplane.Member, len(r.sess.Members))
	for i, m := range r.sess.Members {
		m.Secret = ""
		m.Online = m.State == controlplane.MemberAdmitted && time.Since(m.LastSeenAt) < controlplane.MemberOnlineAfter
		out.Members[i] = m
	}
	out.Endpoints = map[string]controlplane.Endpoint{}
	for k, v := range r.sess.Endpoints {
		out.Endpoints[k] = v
	}
	out.Leases = map[string]controlplane.Lease{}
	for k, v := range r.sess.Leases {
		if v.Live(time.Now()) {
			out.Leases[k] = v
		}
	}
	return out
}

func (r *record) find(id string) *controlplane.Member {
	for i := range r.sess.Members {
		if r.sess.Members[i].ID == id {
			return &r.sess.Members[i]
		}
	}
	return nil
}

func (r *record) addMember(name, role, machine string) (controlplane.Member, string) {
	r.nextID++
	now := time.Now()
	m := controlplane.Member{
		ID: fmt.Sprintf("m%d", r.nextID), Name: name, Role: role, Machine: machine,
		State: controlplane.MemberAdmitted, JoinedAt: now, LastSeenAt: now,
	}
	if role == controlplane.RoleClient {
		m.Branch = "client/" + name
	}
	secret := randomHex(16)
	r.secrets[m.ID] = secret
	r.sess.Members = append(r.sess.Members, m)
	return m, secret
}

func (r *record) appendEvent(kind string, payload map[string]any) {
	r.events = append(r.events, controlplane.Event{
		Seq: int64(len(r.events) + 1), Kind: kind, Payload: payload, CreatedAt: time.Now(),
	})
}

func (s *Server) caller(r *http.Request, rec *record) (string, bool) {
	id := r.Header.Get(controlplane.MemberHeader)
	secret := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if id == "" || secret == "" || rec.secrets[id] != secret {
		return "", false
	}
	m := rec.find(id)
	return id, m != nil && m.State != controlplane.MemberPending
}

type memberHandler func(w http.ResponseWriter, r *http.Request, rec *record, callerID string)

func (s *Server) member(h memberHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		rec := s.sessions[r.PathValue("pin")]
		if rec == nil || !rec.live() {
			s.mu.Unlock()
			http.Error(w, "unknown or expired pin", http.StatusNotFound)
			return
		}
		id, ok := s.caller(r, rec)
		if !ok {
			s.mu.Unlock()
			http.Error(w, "not a member of this session", http.StatusUnauthorized)
			return
		}
		if m := rec.find(id); m != nil {
			m.LastSeenAt = time.Now()
		}
		h(w, r, rec, id)
		s.mu.Unlock()
		if r.Method != http.MethodGet {
			s.wake()
		}
	}
}

func (s *Server) self(h memberHandler) http.HandlerFunc {
	return s.member(func(w http.ResponseWriter, r *http.Request, rec *record, id string) {
		if r.PathValue("id") != id {
			http.Error(w, "a member may only act as itself", http.StatusForbidden)
			return
		}
		h(w, r, rec, id)
	})
}

func (s *Server) claim(w http.ResponseWriter, r *http.Request) {
	var req controlplane.ClaimRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.mu.Lock()
	res, status, msg := s.claimLocked(r, req)
	s.mu.Unlock()
	if status != http.StatusOK {
		http.Error(w, msg, status)
		return
	}
	s.wake()
	writeJSON(w, res)
}

func (s *Server) claimLocked(r *http.Request, req controlplane.ClaimRequest) (controlplane.ClaimResponse, int, string) {
	pin := strings.TrimSpace(req.PIN)
	rec := s.sessions[pin]
	if req.Revive {
		switch {
		case rec == nil:
			return controlplane.ClaimResponse{}, http.StatusNotFound, "unknown pin"
		case rec.live():
			return controlplane.ClaimResponse{}, http.StatusConflict, "the session is live; join it"
		}
		rec = s.create(pin, rec.sess.Generation+1)
		rec.sess.Stack = req.Stack
		m, secret := rec.addMember(memberName(req), roleOr(req.MemberRole, controlplane.RoleClient), req.HostMachine)
		rec.find(m.ID).Capability = req.Capability
		return controlplane.ClaimResponse{
			Session: rec.view(), Created: true, MemberID: m.ID, Secret: secret,
			Message: "session " + pin + " is back; `club join " + pin + "` brings this machine into it",
		}, http.StatusOK, ""
	}
	if pin == "" {
		pin = s.freshPIN()
	} else if err := controlplane.ValidatePIN(pin); err != nil {
		return controlplane.ClaimResponse{}, http.StatusBadRequest, err.Error()
	}
	if rec == nil {
		rec = s.create(pin, 1)
		rec.sess.Stack = req.Stack
		m, secret := rec.addMember(memberName(req), roleOr(req.MemberRole, controlplane.RoleHost), req.HostMachine)
		rec.find(m.ID).Capability = req.Capability
		return controlplane.ClaimResponse{Session: rec.view(), Created: true, MemberID: m.ID, Secret: secret}, http.StatusOK, ""
	}
	if !rec.live() {
		return controlplane.ClaimResponse{}, http.StatusNotFound, "unknown or expired pin"
	}
	id, ok := s.caller(r, rec)
	if !ok {
		return controlplane.ClaimResponse{}, http.StatusUnauthorized, "not a member of this session"
	}
	if req.LocalGeneration < rec.sess.Generation && !req.Takeover {
		return controlplane.ClaimResponse{Session: rec.view(), JoinOnly: true, MemberID: id}, http.StatusOK, ""
	}
	rec.sess.HostMachine = req.HostMachine
	if req.Takeover {
		rec.sess.Generation++
		rec.sess.Leases = map[string]controlplane.Lease{}
		rec.grant(controlplane.ServiceGit, id, controlplane.LeaseRequest{TTLSeconds: 2*controlplane.DefaultLeaseTTL + 5})
		rec.appendEvent("host.takeover", map[string]any{"memberId": id})
		return controlplane.ClaimResponse{Session: rec.view(), Takeover: true, MemberID: id}, http.StatusOK, ""
	}
	return controlplane.ClaimResponse{Session: rec.view(), Resumed: true, MemberID: id}, http.StatusOK, ""
}

func (s *Server) create(pin string, generation int) *record {
	now := time.Now()
	rec := &record{
		sess: controlplane.Session{
			PIN: pin, Generation: generation, Status: controlplane.StatusLive,
			Endpoints: map[string]controlplane.Endpoint{}, Leases: map[string]controlplane.Lease{},
			Access: controlplane.AccessOpen, CreatedAt: now, UpdatedAt: now, ExpiresAt: now.Add(controlplane.IdleTTL),
		},
		secrets: map[string]string{},
		knocks:  map[string]string{},
		decided: map[string]controlplane.RedeemResult{},
	}
	if s.relay != "" {
		rec.sess.RelayAddr, rec.sess.SessionKey = s.relay, sessionnet.NewKey().String()
	}
	if old := s.sessions[pin]; old != nil {
		rec.nextID = old.nextID
	}
	s.sessions[pin] = rec
	return rec
}

func (s *Server) freshPIN() string {
	for {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
		for i := range b {
			b[i] = alphabet[int(b[i])%len(alphabet)]
		}
		pin := string(b)
		if s.sessions[pin] == nil && controlplane.ValidatePIN(pin) == nil {
			return pin
		}
	}
}

func (s *Server) redeem(w http.ResponseWriter, r *http.Request) {
	var req controlplane.RedeemRequest
	if !readJSON(w, r, &req) {
		return
	}
	s.mu.Lock()
	rec := s.sessions[r.PathValue("pin")]
	if rec == nil || !rec.live() {
		s.mu.Unlock()
		http.Error(w, "unknown or expired pin", http.StatusNotFound)
		return
	}
	id, knocked := rec.knocks[req.RequestID]
	if !knocked {
		rec.nextID++
		id = fmt.Sprintf("m%d", rec.nextID)
		rec.knocks[req.RequestID] = id
		rec.pending = append(rec.pending, controlplane.Member{
			ID: id, Name: req.Name, Machine: req.Machine, Role: controlplane.RoleClient,
			State: controlplane.MemberPending, LastSeenAt: time.Now(),
		})
	}
	s.mu.Unlock()
	s.wake()

	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	b, _ := json.Marshal(controlplane.RedeemPending{MemberID: id, RequestID: req.RequestID})
	fmt.Fprintf(w, "event: pending\ndata: %s\n\n", b)
	w.(http.Flusher).Flush()

	s.mu.Lock()
	for {
		rec = s.sessions[r.PathValue("pin")]
		if res, ok := rec.decided[id]; ok {
			delete(rec.decided, id)
			s.mu.Unlock()
			b, _ := json.Marshal(res)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", res.Decision, b)
			return
		}
		changed := s.changed
		s.mu.Unlock()
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
		s.mu.Lock()
	}
}

func (s *Server) pending(w http.ResponseWriter, _ *http.Request, rec *record, _ string) {
	writeJSON(w, append([]controlplane.Member{}, rec.pending...))
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request, rec *record, _ string) {
	var d controlplane.MemberDecision
	if !readJSON(w, r, &d) {
		return
	}
	id := r.PathValue("id")
	for i, m := range rec.pending {
		if m.ID != id {
			continue
		}
		rec.pending = append(rec.pending[:i], rec.pending[i+1:]...)
		if d.Decision != controlplane.DecisionAccept {
			rec.decided[id] = controlplane.RedeemResult{Decision: "declined", Message: "declined"}
			m.State = controlplane.MemberLeft
			writeJSON(w, m)
			return
		}
		now := time.Now()
		m.State, m.Branch, m.JoinedAt, m.LastSeenAt = controlplane.MemberAdmitted, "client/"+m.Name, now, now
		secret := randomHex(16)
		rec.secrets[id] = secret
		rec.sess.Members = append(rec.sess.Members, m)
		rec.decided[id] = controlplane.RedeemResult{Decision: "accepted", MemberID: id, Secret: secret, Session: rec.view()}
		writeJSON(w, m)
		return
	}
	http.Error(w, "no pending join request "+id, http.StatusNotFound)
}

func (s *Server) getSession(w http.ResponseWriter, _ *http.Request, rec *record, _ string) {
	writeJSON(w, rec.view())
}

func (s *Server) addMember(w http.ResponseWriter, r *http.Request, rec *record, callerID string) {
	var req controlplane.MemberJoinRequest
	if !readJSON(w, r, &req) {
		return
	}
	if me := rec.find(callerID); me != nil && me.Name == req.Name {
		me.State = controlplane.MemberAdmitted
		me.Machine, me.Harness, me.Capability = req.Machine, req.Harness, req.Capability
		writeJSON(w, map[string]any{"memberId": me.ID, "member": *me})
		return
	}
	m, secret := rec.addMember(req.Name, roleOr(req.Role, controlplane.RoleClient), req.Machine)
	writeJSON(w, map[string]any{"memberId": m.ID, "member": m, "secret": secret})
}

func (s *Server) heartbeat(w http.ResponseWriter, r *http.Request, rec *record, id string) {
	var upd controlplane.MemberUpdate
	if !readJSON(w, r, &upd) {
		return
	}
	m := rec.find(id)
	applyUpdate(m, upd)
	writeJSON(w, *m)
}

func applyUpdate(m *controlplane.Member, upd controlplane.MemberUpdate) {
	m.State = controlplane.MemberAdmitted
	if upd.Branch != "" {
		m.Branch = upd.Branch
	}
	if upd.HeadSHA != "" {
		m.HeadSHA = upd.HeadSHA
	}
	if upd.MainMirrorSHA != "" {
		m.MainMirrorSHA, m.MainMirrorHeight = upd.MainMirrorSHA, upd.MainMirrorHeight
	}
	if upd.Harness != "" {
		m.Harness = upd.Harness
	}
	if upd.Capability != nil {
		m.Capability = upd.Capability
	}
	if upd.Role != "" {
		m.Role = upd.Role
	}
}

func (s *Server) leave(w http.ResponseWriter, _ *http.Request, rec *record, id string) {
	m := rec.find(id)
	m.State = controlplane.MemberLeft
	m.LastSeenAt = time.Time{}
	for service, l := range rec.sess.Leases {
		if l.Owner == id {
			delete(rec.sess.Leases, service)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) memberSync(w http.ResponseWriter, r *http.Request, rec *record, id string) {
	var req controlplane.MemberSync
	if !readJSON(w, r, &req) {
		return
	}
	applyUpdate(rec.find(id), req.Update)
	res := controlplane.MemberSyncResult{Generation: rec.sess.Generation}
	if req.Generation != 0 && req.Generation < rec.sess.Generation {
		res.Conflict = true
	} else {
		for kind, put := range req.Endpoints {
			rec.putEndpoint(kind, put)
		}
		if req.Convergence != nil {
			rec.putConvergence(*req.Convergence)
		}
		if req.Conductor != nil {
			c := *req.Conductor
			rec.sess.Conductor = &c
		}
	}
	for _, service := range req.Hold {
		l, held := rec.sess.Leases[service]
		if !held || l.Owner != id || !l.Live(time.Now()) {
			res.Lost = append(res.Lost, service)
			continue
		}
		l.ExpiresAt = time.Now().Add(controlplane.DefaultLeaseTTL * time.Second)
		rec.sess.Leases[service] = l
	}
	if req.WantSnapshot {
		v := rec.view()
		res.Session = &v
	}
	writeJSON(w, res)
}

func (rec *record) putEndpoint(kind string, put controlplane.EndpointPut) {
	now := time.Now()
	rec.sess.Endpoints[kind] = controlplane.Endpoint{
		URL: put.URL, Host: put.Host, Port: put.Port, Source: put.Source, Direct: put.Direct, UpdatedAt: &now,
	}
}

func (rec *record) putConvergence(c controlplane.Convergence) {
	before := ""
	if rec.sess.Convergence != nil {
		before = rec.sess.Convergence.MainSHA
	}
	rec.sess.Convergence = &c
	if c.MainSHA != "" && c.MainSHA != before {
		rec.appendEvent("main.advanced", map[string]any{"sha": c.MainSHA})
	}
}

func (s *Server) putEndpoint(w http.ResponseWriter, r *http.Request, rec *record, _ string) {
	var put controlplane.EndpointPut
	if !readJSON(w, r, &put) {
		return
	}
	if put.Generation != 0 && put.Generation < rec.sess.Generation {
		writeConflict(w, rec.sess.Generation)
		return
	}
	rec.putEndpoint(r.PathValue("kind"), put)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) clearEndpoint(w http.ResponseWriter, r *http.Request, rec *record, _ string) {
	delete(rec.sess.Endpoints, r.PathValue("kind"))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) claimLease(w http.ResponseWriter, r *http.Request, rec *record, id string) {
	var req controlplane.LeaseRequest
	if !readJSON(w, r, &req) {
		return
	}
	service := r.PathValue("service")
	if l, ok := rec.sess.Leases[service]; ok && l.Live(time.Now()) && l.Owner != id && !req.Force {
		http.Error(w, fmt.Sprintf("%v: %s holds %s", controlplane.ErrLeaseHeld, l.OwnerName, service), http.StatusConflict)
		return
	}
	writeJSON(w, rec.grant(service, id, req))
}

func (rec *record) grant(service, owner string, req controlplane.LeaseRequest) controlplane.Lease {
	ttl := req.TTLSeconds
	if ttl <= 0 {
		ttl = controlplane.DefaultLeaseTTL
	}
	prev := rec.sess.Leases[service]
	now := time.Now()
	l := controlplane.Lease{
		Service: service, Owner: owner, Machine: req.Machine, Generation: prev.Generation,
		ExpiresAt: now.Add(time.Duration(ttl) * time.Second), UpdatedAt: now,
	}
	if m := rec.find(owner); m != nil {
		l.OwnerName = m.Name
		if l.Machine == "" {
			l.Machine = m.Machine
		}
	}
	if prev.Owner != owner {
		l.Generation++
	}
	rec.sess.Leases[service] = l
	return l
}

func (s *Server) leaseAction(w http.ResponseWriter, r *http.Request, rec *record, id string) {
	var req controlplane.LeaseRequest
	if !readJSON(w, r, &req) {
		return
	}
	service := r.PathValue("service")
	l, held := rec.sess.Leases[service]
	mine := held && l.Owner == id && l.Live(time.Now())
	switch r.PathValue("action") {
	case "renew":
		if !mine {
			http.Error(w, fmt.Sprintf("%v: %s is not yours", controlplane.ErrLeaseHeld, service), http.StatusConflict)
			return
		}
		writeJSON(w, rec.grant(service, id, req))
	case "handover":
		if !mine || rec.find(req.To) == nil {
			http.Error(w, fmt.Sprintf("%v: cannot hand %s over", controlplane.ErrLeaseHeld, service), http.StatusConflict)
			return
		}
		writeJSON(w, rec.grant(service, req.To, req))
	case "start-failed":
		if held {
			l.StartFailure = &controlplane.StartFailure{MemberID: id, Name: req.Name, Machine: req.Machine, Reason: req.StartFailReason, At: time.Now()}
			rec.sess.Leases[service] = l
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		http.NotFound(w, r)
	}
}

func (s *Server) releaseLease(w http.ResponseWriter, r *http.Request, rec *record, id string) {
	service := r.PathValue("service")
	if l, ok := rec.sess.Leases[service]; ok && l.Owner == id {
		delete(rec.sess.Leases, service)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putConvergence(w http.ResponseWriter, r *http.Request, rec *record, _ string) {
	var c controlplane.Convergence
	if !readJSON(w, r, &c) {
		return
	}
	rec.putConvergence(c)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) putConductor(w http.ResponseWriter, r *http.Request, rec *record, _ string) {
	var c controlplane.ConductorRecord
	if !readJSON(w, r, &c) {
		return
	}
	rec.sess.Conductor = &c
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) cutover(w http.ResponseWriter, r *http.Request, rec *record, _ string) {
	var req controlplane.CutoverRequest
	if !readJSON(w, r, &req) {
		return
	}
	if req.Generation < rec.sess.Generation {
		writeConflict(w, rec.sess.Generation)
		return
	}
	rec.sess.Generation = req.Generation + 1
	rec.sess.HostMachine = req.HostMachine
	rec.putEndpoint(controlplane.EndpointGit, controlplane.EndpointPut{URL: req.NewGitURL})
	rec.appendEvent("host.cutover", map[string]any{"gitUrl": req.NewGitURL})
	writeJSON(w, rec.view())
}

func (s *Server) end(w http.ResponseWriter, _ *http.Request, rec *record, id string) {
	rec.appendEvent(controlplane.EventSessionEnded, map[string]any{"memberId": id, "name": rec.find(id).Name})
	rec.sess.Status = controlplane.StatusEnded
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) postEvent(w http.ResponseWriter, r *http.Request, rec *record, _ string) {
	var e controlplane.EventPost
	if !readJSON(w, r, &e) {
		return
	}
	rec.appendEvent(e.Kind, e.Payload)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) events(w http.ResponseWriter, r *http.Request, rec *record, _ string) {
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		writeJSON(w, eventsSince(rec, since))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	pin := rec.sess.PIN
	for {
		frame, err := json.Marshal(map[string]any{"session": rec.view(), "events": eventsSince(rec, since)})
		if err != nil {
			return
		}
		if n := len(rec.events); n > 0 {
			since = rec.events[n-1].Seq
		}
		ended := !rec.live()
		changed := s.changed
		s.mu.Unlock()
		_, werr := fmt.Fprintf(w, "event: session\ndata: %s\n\n", frame)
		if werr == nil {
			w.(http.Flusher).Flush()
		}
		stop := werr != nil || ended
		if !stop {
			select {
			case <-changed:
			case <-r.Context().Done():
				stop = true
			}
		}
		s.mu.Lock()
		if stop {
			return
		}
		if rec = s.sessions[pin]; rec == nil {
			return
		}
	}
}

func eventsSince(rec *record, since int64) []controlplane.Event {
	out := []controlplane.Event{}
	for _, e := range rec.events {
		if e.Seq > since {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

func memberName(req controlplane.ClaimRequest) string {
	if req.MemberName != "" {
		return req.MemberName
	}
	if req.HostMachine != "" {
		return req.HostMachine
	}
	return "host"
}

func roleOr(role, fallback string) string {
	if role == "" {
		return fallback
	}
	return role
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.ContentLength == 0 {
		return true
	}
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func writeConflict(w http.ResponseWriter, generation int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusConflict)
	_ = json.NewEncoder(w).Encode(controlplane.GenerationConflict{
		Error: "generation conflict", CurrentGeneration: generation, DemoteToClient: true,
	})
}

func (s *Server) PendingID(pin, name string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r := s.sessions[pin]; r != nil {
		for _, m := range r.pending {
			if m.Name == name {
				return m.ID
			}
		}
	}
	return ""
}
