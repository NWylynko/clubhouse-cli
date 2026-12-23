package joindaemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	neturl "net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/durability"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/hoststart"
	"github.com/nwylynko/clubhouse-cli/netbind"
	"github.com/nwylynko/clubhouse-cli/placement"
	"github.com/nwylynko/clubhouse-cli/runfile"
	"github.com/nwylynko/clubhouse-cli/runtime"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

func (j *Joined) newPlacementLoop() *placement.Loop {
	return &placement.Loop{
		Control:  j.Control,
		PIN:      j.Session.PIN,
		MemberID: j.MemberID,
		Name:     strings.TrimPrefix(j.Session.Branch, "client/"),
		Machine:  hostnameOr("this machine"),
		Start:    j.startService,
		Stop:     j.stopService,
		Serves: func(service string) bool {
			return !(service == controlplane.ServiceConductor && j.conductsElsewhereInThisProcess)
		},
		OnChange: func(service, detail string) {
			j.log.Infof("placement: %s %s", service, detail)
		},
	}
}

func (j *Joined) startService(ctx context.Context, service string) error {
	if j.stopping() {
		return fmt.Errorf("start %s: stopping", service)
	}
	switch service {
	case controlplane.ServiceGit:
		return j.serveGit(ctx)
	case controlplane.ServiceDev:
		return j.startDev(ctx)
	case controlplane.ServiceConductor:
		return j.startConductor(ctx)
	}
	return nil
}

func (j *Joined) stopService(_ context.Context, service string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	switch service {
	case controlplane.ServiceDev:
		if j.devHolder != nil {
			_ = j.devHolder.Close()
			j.devHolder = nil
		}
		j.devRuntime = nil
		if j.dev != nil {
			_ = j.dev.Stop()
			j.dev = nil
		}
		_ = session.PublishSessionDev(j.Session.PIN, 0, "")
	case controlplane.ServiceConductor:
		if j.fleetLogs != nil {
			j.fleetLogs.Close()
			j.fleetLogs = nil
		}
		j.fleet, j.publisher, j.refreshGate = nil, nil, nil
		if j.fleetHost != nil {
			_ = j.fleetHost.Close(context.Background())
			j.fleetHost = nil
		}
	case controlplane.ServiceGit:
		j.mechanical = nil
		if j.durable != nil {
			j.durable.Close()
			j.durable = nil
		}
		if j.served == nil {
			return nil
		}
		_ = j.served.Close(context.Background())
		j.served = nil
		j.log.Infof("no longer serving git for %s — members follow whoever serves it next", j.Session.PIN)
	}
	return nil
}

func (j *Joined) ServesGit() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.served != nil
}

func (j *Joined) mainToRepoint() string {
	if j.ServesGit() {
		return ""
	}
	return j.Paths.Main
}

func (j *Joined) stopping() bool {
	select {
	case <-j.stop:
		return true
	default:
		return false
	}
}

func (j *Joined) serveGit(ctx context.Context) error {
	j.mirrorMu.Lock()
	defer j.mirrorMu.Unlock()
	if j.ServesGit() {
		return nil
	}
	pin := j.Session.PIN
	host, err := canonical.OpenAt(j.Paths.Main, j.Paths.Checkout, pin)
	if err != nil {
		return fmt.Errorf("serve git: %w", err)
	}
	if _, err := sbGit.Output(ctx, host.Bare, "rev-parse", "--verify", "refs/heads/main"); err != nil {
		return fmt.Errorf("serve git: %s has no main branch: %w", host.Bare, err)
	}
	_ = sbGit.Run(ctx, host.Bare, "config", "http.receivepack", "true")
	j.offerOwnBranch(ctx, host.Bare)

	sessNet, err := j.sessionNetFor(ctx, "git")
	if err != nil {
		return fmt.Errorf("serve git: %w", err)
	}
	host.Bind = netbind.BindForControl(j.Control.Base)
	host.Session = sessNet
	logs := j.logBuffer()
	host.Srv.Logs = logs.String
	host.Srv.LogsSelect = func(stream, phase string) string {
		return logs.Select(devserver.Stream(stream), devserver.Phase(phase))
	}
	host.Srv.LogsSince = logs.Since
	host.Srv.LogsSubscribe = logs.Subscribe
	host.Srv.AllowPause(j.stillHoldsGit)
	url, err := host.StartServer()
	if err != nil && sessNet != nil && errors.Is(err, sessionnet.ErrHolderBusy) {
		url, err = hoststart.WaitForIncumbentToStandDown(ctx, j.log, controlplane.ServiceGit, host.StartServer, j.standDownBound())
	}
	if err != nil {
		_ = host.Close(ctx)
		return fmt.Errorf("serve git: %w", err)
	}
	if j.stopping() {
		_ = host.Close(ctx)
		return fmt.Errorf("serve git: stopping")
	}
	if su := host.SessionRemoteURL(); su != "" {
		url = su
	}
	j.mu.Lock()
	j.served = host
	j.mu.Unlock()
	if err := j.publishGit(ctx, url, host.Srv.SessionDirect()); err != nil {
		j.mu.Lock()
		j.served = nil
		j.mu.Unlock()
		_ = host.Close(ctx)
		return fmt.Errorf("serve git: %w", err)
	}
	mech := j.newMechanicalMerger(ctx)
	j.mu.Lock()
	j.mechanical = mech
	j.mu.Unlock()
	j.startDurableMirror(ctx)
	j.log.Infof("serving git for %s from %s — %s", pin, host.Bare, url)
	return nil
}

func (j *Joined) stillHoldsGit(ctx context.Context) bool {
	_, err := j.Control.RenewLease(ctx, j.Session.PIN, controlplane.LeaseRequest{
		Service: controlplane.ServiceGit, MemberID: j.MemberID,
		Name: strings.TrimPrefix(j.Session.Branch, "client/"), Machine: hostnameOr("this machine"),
		TTLSeconds: controlplane.DefaultLeaseTTL,
	})
	return err == nil
}

func (j *Joined) standDownBound() time.Duration {
	if j.incumbentBound > 0 {
		return j.incumbentBound
	}
	return time.Duration(controlplane.DefaultLeaseTTL) * time.Second
}

func (j *Joined) newMechanicalMerger(ctx context.Context) *conductor.Merger {
	pin := j.Session.PIN
	host, err := canonical.OpenAt(j.Paths.Main, filepath.Join(j.Paths.Root, ".scratch", "merge"), pin)
	if err == nil {
		err = host.EnsureWork(ctx)
	}
	if err != nil {
		j.log.Warnf("serving git, but cannot merge here while the conductor is off: %v", err)
		return nil
	}
	return &conductor.Merger{
		Host: host, ID: sbGit.SessionIdentity("conductor", pin),
		Control: j.Control, PIN: pin,
	}
}

func (j *Joined) tickMechanicalMerger(ctx context.Context) {
	j.mu.Lock()
	m, served := j.mechanical, j.served
	j.mu.Unlock()
	if m == nil || served == nil {
		return
	}
	sess, err := j.Control.Session(ctx, j.Session.PIN)
	if err != nil {
		return
	}
	if l, ok := sess.Leases[controlplane.ServiceConductor]; ok && l.Live(time.Now()) {
		return
	}
	end, ok := served.Srv.BeginWrite()
	if !ok {
		return
	}
	defer end()
	if err := m.Tick(ctx); err != nil && ctx.Err() == nil {
		j.log.Warnf("merge (conductor off, merging without AI): %v", err)
	}
}

func (j *Joined) logBuffer() *devserver.LogBuffer {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.devLogs == nil {
		j.devLogs = &devserver.LogBuffer{}
	}
	return j.devLogs
}

func (j *Joined) offerOwnBranch(ctx context.Context, bare string) {
	if j.Session.Branch == "" || !isRepo(j.Paths.Work) {
		return
	}
	if err := sbGit.Run(ctx, j.Paths.Work, "push", "--quiet", bare, "HEAD:refs/heads/"+j.Session.Branch); err != nil {
		j.log.Debugf("could not offer %s to the copy of main being served (it stays in %s): %v", j.Session.Branch, j.Paths.Work, err)
	}
}

func (j *Joined) publishGit(ctx context.Context, url, direct string) error {
	pin := j.Session.PIN
	sess, err := j.Control.Session(ctx, pin)
	if err != nil {
		return err
	}
	res, err := j.Control.Cutover(ctx, pin, controlplane.CutoverRequest{
		NewGitURL: url, Generation: sess.Generation, HostMachine: hostnameOr("this machine"),
	})
	if err != nil {
		return err
	}
	gen := res.Generation
	if direct != "" {
		gh, gp := splitHostPort(url)
		if err := j.Control.PutEndpoint(ctx, pin, controlplane.EndpointGit, controlplane.EndpointPut{
			URL: url, Host: gh, Port: gp, Direct: direct, Source: "cutover", Generation: gen,
		}); err != nil {
			j.log.Debugf("publish the direct git address: %v", err)
		}
	}
	if logs := hoststart.LogsURLFromGit(url); logs != "" {
		if err := j.Control.PutEndpoint(ctx, pin, controlplane.EndpointLogs, controlplane.EndpointPut{
			URL: logs, Generation: gen, Source: "git",
		}); err != nil {
			j.log.Debugf("publish the logs endpoint: %v", err)
		}
	}
	_ = syncengine.SaveCursors(j.Paths.Cursors, syncengine.Cursors{Endpoint: url, Generation: gen})
	return nil
}

func (j *Joined) startDurableMirror(ctx context.Context) {
	url := ""
	if sess, err := j.Control.Session(ctx, j.Session.PIN); err == nil {
		// raw endpoint ok: the GitHub mirror is an HTTPS URL pushed to, never a session endpoint dialled.
		ep := sess.Endpoints[controlplane.EndpointMirror]
		if url = durability.RequestedURL(ep); url == "" && ep.URL != "" {
			j.log.Warnf("not backing up to %s: an older club recorded it without asking — start a session with --mirror to use it", ep.URL)
		}
	}
	cfg := durability.LoadConfig(url)
	if cfg.RemoteURL == "" {
		return
	}
	pin := j.Session.PIN
	m := &durability.Mirror{
		Bare: j.Paths.Main, Config: cfg,
		LogPath: filepath.Join(j.Paths.Root, "mirror.log"),
		OnStatus: func(kind string, payload map[string]any) {
			j.Control.PublishEventBestEffort(context.Background(), pin, kind, payload)
		},
	}
	j.mu.Lock()
	j.durable = m
	j.mu.Unlock()
	j.log.Infof("snapshotting main to %s", cfg.RemoteURL)
	m.Trigger(ctx)
}

func (j *Joined) mirrorMain(ctx context.Context) {
	j.mu.Lock()
	m := j.durable
	j.mu.Unlock()
	m.Trigger(ctx)
}

func splitHostPort(raw string) (string, int) {
	u, err := neturl.Parse(raw)
	if err != nil || u.Host == "" {
		return "", 0
	}
	p, _ := strconv.Atoi(u.Port())
	return u.Hostname(), p
}

func (j *Joined) WaitForGit(ctx context.Context) (string, error) {
	t := time.NewTicker(250 * time.Millisecond)
	defer t.Stop()
	var last error
	for {
		url, _, err := j.Control.GitURL(ctx, j.Session.PIN)
		if err == nil && url != "" {
			if err = sbGit.Run(ctx, "", "ls-remote", url, "refs/heads/main"); err == nil {
				return url, nil
			}
		}
		if err != nil {
			last = err
		}
		select {
		case <-ctx.Done():
			if last != nil {
				return "", fmt.Errorf("nobody started serving %s's git: %w", j.Session.PIN, last)
			}
			return "", ctx.Err()
		case <-j.stop:
			return "", fmt.Errorf("stopped before %s's git was served", j.Session.PIN)
		case <-t.C:
		}
	}
}

func (j *Joined) sessionNetFor(ctx context.Context, service string) (*gitserver.SessionNet, error) {
	sess, err := j.Control.Session(ctx, j.Session.PIN)
	if err != nil {
		return nil, err
	}
	if sess.RelayAddr == "" {
		return nil, nil
	}
	key, err := sessionnet.ParseKey(sess.SessionKey)
	if err != nil {
		return nil, err
	}
	if key.Zero() {
		return nil, fmt.Errorf("the control plane names relay %s but minted no session key", sess.RelayAddr)
	}
	bind := netbind.BindForControl(j.Control.Base)
	return &gitserver.SessionNet{
		Relay: sess.RelayAddr, PIN: sess.PIN, Key: key, Context: context.WithoutCancel(ctx),
		Direct: hoststart.DirectIsPublishable(bind),
		Ticket: j.Control.HolderTicket(sess.PIN, service),
	}, nil
}

func (j *Joined) devCheckout(ctx context.Context) (*canonical.Host, error) {
	host, err := canonical.OpenAt(j.Paths.Main, j.Paths.Checkout, j.Session.PIN)
	if err != nil {
		return nil, err
	}
	if err := host.EnsureWork(ctx); err != nil {
		return nil, fmt.Errorf("check out main for the dev server: %w", err)
	}
	if err := host.SyncWorkToMain(ctx); err != nil {
		return nil, fmt.Errorf("bring the dev server's checkout up to main: %w", err)
	}
	return host, nil
}

func (j *Joined) startDev(ctx context.Context) error {
	host, err := j.devCheckout(ctx)
	if err != nil {
		return err
	}
	work := host.Work

	declared := runfile.Read(work)
	install := runfile.Resolve(nil, declared.Install, func() []string { return devserver.DetectInstall(work) })
	dev := runfile.Resolve(nil, declared.Dev, func() []string { return devserver.DetectDev(work) })
	if len(dev) == 0 {
		return fmt.Errorf("this project declares no dev command (%s) and none could be detected", runfile.Path)
	}
	logs := j.logBuffer()
	if len(install) > 0 {
		if err := devserver.Install(ctx, work, install,
			logs.Writer(devserver.StreamStderr, devserver.PhaseInstall)); err != nil {
			j.log.Warnf("install failed (starting dev anyway): %v", err)
		}
	}
	sup := &devserver.Supervisor{WorkDir: work, Command: dev, Logs: logs}
	if err := sup.Start(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	sess, err := j.Control.Session(ctx, j.Session.PIN)
	if err != nil {
		_ = sup.Stop()
		return fmt.Errorf("start dev: read session: %w", err)
	}
	rt := &runtime.Reconciler{
		WorkDir: work, Dev: sup, Control: j.Control, PIN: j.Session.PIN, Generation: sess.Generation,
		SessionNetwork: sess.RelayAddr != "",
	}
	var holder *devserver.Holder
	if sessNet, err := j.sessionNetFor(ctx, "dev"); err != nil {
		_ = sup.Stop()
		return fmt.Errorf("start dev: %w", err)
	} else if sessNet != nil {
		if sup.Port() <= 0 {
			_ = sup.Stop()
			return fmt.Errorf("start dev: the dev server has no port to publish")
		}
		opt := devserver.HolderOptions{
			Relay: sessNet.Relay, PIN: sessNet.PIN, Key: sessNet.Key, Port: sup.Port, Ticket: sessNet.Ticket,
		}
		if sessNet.Direct {
			if dln, advHost, err := netbind.ListenAdvertise(netbind.BindForControl(j.Control.Base), 0); err == nil {
				opt.DirectListener = dln
				opt.DirectAdvertise = net.JoinHostPort(advHost, strconv.Itoa(dln.Addr().(*net.TCPAddr).Port))
			}
		}
		h, err := devserver.StartHolder(context.WithoutCancel(ctx), opt)
		if err != nil {
			_ = sup.Stop()
			return fmt.Errorf("start dev: %w", err)
		}
		holder = h
		rt.SetSessionDev(h.URL(), h.Direct())
	}
	j.mu.Lock()
	j.dev, j.devHolder, j.devRuntime, j.devInstall = sup, holder, rt, install
	j.mu.Unlock()
	rt.AnnounceDev(ctx)
	j.log.Infof("dev server running here: %s", devserver.CommandText(dev))
	return nil
}

func (j *Joined) followMainInDevCheckout(ctx context.Context) {
	j.mu.Lock()
	sup, rt, install := j.dev, j.devRuntime, j.devInstall
	j.mu.Unlock()
	if sup == nil || sup.WorkDir == "" || j.Paths.Main == "" {
		return
	}
	work := sup.WorkDir
	old, _ := sbGit.Output(ctx, work, "rev-parse", "HEAD")
	host := &canonical.Host{Bare: j.Paths.Main, Work: work}
	if err := host.SyncWorkToMain(ctx); err != nil {
		if !j.stopping() {
			j.log.Debugf("bring the dev server's checkout up to main: %v", err)
		}
		return
	}
	now, _ := sbGit.Output(ctx, work, "rev-parse", "HEAD")
	old, now = strings.TrimSpace(old), strings.TrimSpace(now)
	if old == "" || now == "" || old == now {
		return
	}
	j.log.Infof("main advanced %s → %s — reinstalling deps / reconciling the dev server", shortSHA(old), shortSHA(now))
	sup.ClearGiveUp()
	if err := devserver.PostMergeInstall(ctx, work, old, now, install, sbGit.Output,
		j.logBuffer().Writer(devserver.StreamStderr, devserver.PhaseInstall)); err != nil && !j.stopping() {
		j.log.Warnf("post-merge install: %v", err)
	}
	if rt != nil {
		if _, err := rt.ReconcileFromTo(ctx, old, now); err != nil && !j.stopping() {
			j.log.Warnf("runtime reconcile: %v", err)
		}
	}
}

func (j *Joined) keepDevPublished(ctx context.Context) {
	j.mu.Lock()
	sup, rt := j.dev, j.devRuntime
	j.mu.Unlock()
	if sup == nil || rt == nil {
		return
	}
	if sess, err := j.Control.Session(ctx, j.Session.PIN); err == nil && sess.Generation > 0 {
		rt.SetGeneration(sess.Generation)
	}
	if sup.Running() {
		rt.AnnounceDev(ctx)
		return
	}
	if !sup.NeedsRestart() {
		return
	}
	waited := sup.WaitingForPort()
	if err := sup.Restart(context.WithoutCancel(ctx)); err != nil {
		j.log.Warnf("dev server %q could not be restarted: %v", devserver.CommandText(sup.Command), err)
		return
	}
	if !waited {
		j.log.Infof("dev server %q had exited — restarted it", devserver.CommandText(sup.Command))
	}
	rt.AnnounceDev(ctx)
}

func (j *Joined) startConductor(ctx context.Context) error {
	published := j.publishedGitEndpoint(ctx)
	url, _, err := j.Control.GitURL(ctx, j.Session.PIN)
	if err != nil {
		return canonical.ExplainRemoteOpenFailure(j.Session.PIN, published, err)
	}
	host, err := canonical.OpenRemote(ctx, j.Paths.Replica, j.Session.PIN, url)
	if err != nil {
		return canonical.ExplainRemoteOpenFailure(j.Session.PIN, published, err)
	}
	built := conductor.BuildSessionFleet(ctx, conductor.SessionFleetSpec{
		Host: host, ID: sbGit.SessionIdentity("conductor", j.Session.PIN),
		Control: j.Control, PIN: j.Session.PIN, Fallback: harness.FirstUsable(ctx),
	})
	if !built.HasIntelligence() {
		_ = host.Close(ctx)
		return fmt.Errorf("no logged-in harness CLI on this machine for any role the session named")
	}
	j.mu.Lock()
	j.fleet, j.fleetHost, j.publisher, j.fleetLogs = built.Fleet, host, built.Publisher, built.Logs
	j.mu.Unlock()
	j.log.Infof("conducting %s from this machine — %s", j.Session.PIN, built.Summary())
	return nil
}

func (j *Joined) publishedGitEndpoint(ctx context.Context) string {
	sess, err := j.Control.Session(ctx, j.Session.PIN)
	if err != nil {
		return ""
	}
	// raw endpoint ok: named for a human, never dialled.
	return sess.Endpoints[controlplane.EndpointGit].URL
}

func (j *Joined) fleetLoop() {
	ctx, cancel := context.WithCancel(context.Background())
	var children sync.WaitGroup
	defer children.Wait()
	defer cancel()
	children.Add(2)
	go func() {
		defer children.Done()
		select {
		case <-j.stop:
		case <-ctx.Done():
		}
		cancel()
	}()
	go func() {
		defer children.Done()
		j.publishRoleState(ctx)
	}()
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-j.stop:
			return
		case <-t.C:
			j.tickFleet(ctx)
		}
	}
}

func (j *Joined) publishRoleState(ctx context.Context) {
	t := time.NewTicker(conductor.StatePublishInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			j.mu.Lock()
			p := j.publisher
			j.mu.Unlock()
			p.Publish(ctx)
		}
	}
}

func (j *Joined) tickFleet(ctx context.Context) {
	j.tickMechanicalMerger(ctx)
	j.mu.Lock()
	fleet, host := j.fleet, j.fleetHost
	j.mu.Unlock()
	if fleet == nil {
		return
	}
	if host != nil {
		j.mu.Lock()
		if j.refreshGate == nil {
			j.refreshGate = conductor.NewRefreshGate(j.Control, j.Session.PIN, host.RemoteURL() != "")
		}
		gate := j.refreshGate
		j.mu.Unlock()
		if gate.Due(time.Now()) {
			_ = host.Refresh(ctx)
		}
	}
	if err := fleet.TickRoles(ctx); err != nil && ctx.Err() == nil {
		j.log.Warnf("conductor tick: %v", err)
	}
	if err := fleet.TickAfter(ctx); err != nil && ctx.Err() == nil {
		j.log.Warnf("conductor tick: %v", err)
	}
}
