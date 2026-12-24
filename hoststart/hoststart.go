package hoststart

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwylynko/clubhouse-cli/admission"
	"github.com/nwylynko/clubhouse-cli/boxexec"
	"github.com/nwylynko/clubhouse-cli/boxwatch"
	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/contracts"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/detect"
	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/durability"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/gitserver"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/netbind"
	"github.com/nwylynko/clubhouse-cli/placement"
	"github.com/nwylynko/clubhouse-cli/runfile"
	"github.com/nwylynko/clubhouse-cli/runtime"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
	"github.com/nwylynko/clubhouse-cli/starter"
	"github.com/nwylynko/clubhouse-cli/syncengine"
	"github.com/nwylynko/clubhouse-cli/telemetry"
	"github.com/nwylynko/clubhouse-cli/update"
)

type ErrJoinAsClient struct {
	Message string
	Session controlplane.Session
}

func (e *ErrJoinAsClient) Error() string { return e.Message }

type Options struct {
	PIN            string
	Name           string
	SeedDir        string
	SeedURL        string
	Conductor      string
	Model          string
	Brief          string
	Starter        string
	Brain          *harness.Client
	Agents         map[string]controlplane.RoleAgent
	Brains         map[string]*harness.Client
	Control        *controlplane.Client
	DevCommand     []string
	InstallCommand []string
	ServeOnly      bool
	Takeover       bool
	MirrorURL      string
	BoxBoot        bool
}

const (
	roleMerger  = "merger"
	roleWatcher = "error-watcher"
	roleSetup   = "setup"
)

var fleetRoles = []string{roleMerger, roleWatcher, roleSetup}

func resolveBrains(opt Options, log *logx.Logger) map[string]*harness.Client {
	shared := opt.Brain
	if shared == nil {
		shared = harness.Lookup(opt.Conductor, opt.Model)
	}
	out := make(map[string]*harness.Client, len(fleetRoles))
	for _, role := range fleetRoles {
		if c, ok := opt.Brains[role]; ok {
			out[role] = c
			continue
		}
		a, ok := opt.Agents[role]
		if !ok || a.Harness == "" {
			out[role] = shared
			continue
		}
		if !harness.IsAvailable(a.Harness) {
			log.Warnf("role %s asked for %s, which is not installed here — running it mechanically. "+
				"Install %s (or elect a machine that has it) to restore the session's choice.", role, a.Harness, a.Harness)
			out[role] = nil
			continue
		}
		out[role] = harness.Lookup(a.Harness, a.Model)
	}
	return out
}

func harnessName(c *harness.Client) string {
	if c == nil {
		return ""
	}
	return string(c.Name)
}

func PublishAgents(ctx context.Context, client *controlplane.Client, pin string, opt Options) {
	roles := map[string]controlplane.RoleAgent{}
	for _, role := range fleetRoles {
		switch a, ok := opt.Agents[role]; {
		case ok && a.Harness != "":
			roles[role] = a
		case opt.Conductor != "":
			roles[role] = controlplane.RoleAgent{Harness: opt.Conductor, Model: opt.Model}
		}
	}
	if len(roles) == 0 || client == nil {
		return
	}
	primary := roles[roleMerger]
	_ = client.PutConductor(ctx, pin, controlplane.ConductorRecord{
		Harness: primary.Harness, Model: primary.Model, Roles: roles,
	})
}

type Running struct {
	PIN               string
	Host              *canonical.Host
	Fleet             *conductor.Fleet
	Runtime           *runtime.Reconciler
	Dev               *devserver.Supervisor
	Control           *controlplane.Client
	GitURL            string
	GitDirect         string
	DemoURL           string
	ControlURL        string
	MemberID          string
	WorkDir           string
	Branch            string
	Machine           string
	InstallCommand    []string
	Stack             *controlplane.StackInfo
	Placement         *placement.Loop
	sessionNet        *gitserver.SessionNet
	conducts          bool
	bind              string
	devHolder         *devserver.Holder
	devHolderM        sync.Mutex
	execHolder        *boxexec.Holder
	execHolderM       sync.Mutex
	gen               atomic.Int64
	logs              *devserver.LogBuffer
	log               *logx.Logger
	stopHB            chan struct{}
	heartbeats        sync.WaitGroup
	demoted           chan struct{}
	stopReason        atomic.Value
	Outbox            *controlplane.Outbox
	Mirror            *durability.Mirror
	stoppedGitPublish atomic.Bool
}

func (r *Running) StopReason() string {
	s, _ := r.stopReason.Load().(string)
	return s
}

func (r *Running) stopHosting(reason string) {
	select {
	case <-r.demoted:
		return
	default:
	}
	r.stopReason.Store(reason)
	close(r.demoted)
}

func (r *Running) Generation() int { return int(r.gen.Load()) }

func Start(ctx context.Context, opt Options) (r *Running, err error) {
	pin := opt.PIN
	handed := pin != ""
	if handed {
		if err := controlplane.ValidatePIN(pin); err != nil {
			return nil, err
		}
	}

	if _, err := durability.NormalizeRemoteURL(opt.MirrorURL); err != nil {
		return nil, err
	}

	log := logx.New("serve")
	var localGen int
	if handed {
		localGen = syncengine.LoadCursors(session.ForPin(pin).Cursors).Generation
	}

	client := opt.Control
	if client == nil {
		client = controlplane.NewClient(controlplane.BaseURL(""))
	}
	boxMemberID := ""

	log.Infof("control plane %s — connecting", client.Base)
	health, herr := client.Wake(ctx)
	if errors.Is(herr, controlplane.ErrUpgradeRequired) {
		return nil, herr
	}
	if herr != nil {
		return nil, fmt.Errorf("control plane %s unreachable: %w", client.Base, herr)
	}
	log.Infof("control plane ok — %s (db %s)", client.Base, health.DB)

	if secret := strings.TrimSpace(os.Getenv("CLUB_MEMBER_SECRET")); secret != "" {
		if !handed {
			return nil, fmt.Errorf("CLUB_MEMBER_SECRET set but no PIN was handed — box boot requires --pin")
		}
		id := strings.TrimSpace(os.Getenv("CLUB_MEMBER_ID"))
		if err := session.WriteMembership(pin, id, secret); err != nil {
			return nil, fmt.Errorf("plant invited membership: %w", err)
		}
		client.RememberMembership(pin, id, secret)
		boxMemberID = id

		recordFromBootOnwards(ctx, client, pin, id, log)

		defer func() {
			if err != nil {
				reportBoxBootFailure(ctx, client, pin, boxMemberID, err, log)
			}
		}()
	}

	bind := netbind.BindForControl(client.Base)
	remoteControl := !netbind.LoopbackURL(client.Base)
	switch {
	case bind == "auto":
		ip, _ := netbind.AdvertiseHostMode("auto")
		log.Infof("control plane is remote — direct session dials will use %s; plain git stays on loopback", ip)
	case bind == "" && remoteControl:
		_, err := netbind.RoutableIP()
		log.Warnf("control plane is remote but this machine has no routable address (%v) — no direct dial; clients reach git via the relay", err)
	}

	hostname, _ := os.Hostname()
	stack := ProjectStack(ProjectRuntime(opt.Starter, opt.DevCommand, opt.SeedDir))
	name := defaultMemberName(opt)
	memberRole := controlplane.RoleClient
	if opt.ServeOnly {
		memberRole = controlplane.RoleBox
	}
	overlay := ""
	if pin != "" {
		overlay = "club-" + pin + ".host"
	}
	if pin != "" {
		if moved, err := session.MigrateLayout(pin); err != nil {
			return nil, err
		} else if moved {
			log.Infof("moved this machine's copy of %s's main branch to %s", pin, session.ForPin(pin).Main)
		}
	}
	claimCtx := ctx
	if opt.Takeover && pin != "" {
		var done func()
		claimCtx, done, err = prepareTakeover(ctx, client, pin, opt.SeedURL, log)
		if err != nil {
			log.Errorf("not taking over %s: %v", pin, err)
			return nil, err
		}
		defer done()
	}
	giveBack := func(pin string) {
		relCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		if rerr := client.ReleaseLease(relCtx, pin, controlplane.ServiceGit); rerr != nil {
			log.Warnf("could not give %s's git back: %v", pin, rerr)
		}
	}

	claim, err := client.Claim(claimCtx, controlplane.ClaimRequest{
		PIN: pin, HostMachine: hostname, LocalGeneration: localGen,
		OverlayAddr: overlay,
		Stack:       stack,
		Harness:     opt.Conductor, SeedURL: opt.SeedURL,
		Takeover: opt.Takeover, MemberName: name, MemberRole: memberRole,
		Starter:    starter.KnownID(opt.Starter),
		Capability: controlplane.CapFromProfile(detect.Probe()),
		ServesDev:  opt.Takeover && pin != "" && servesDevFrom(ctx, session.ForPin(pin), opt),
	})
	if err != nil {
		if opt.Takeover && pin != "" {
			// The claim may have landed with its answer lost, so the previous
			// host is left to ask the control plane before it accepts writes.
			giveBack(pin)
		}
		return nil, fmt.Errorf("control plane claim: %w", err)
	}
	if claim.Takeover {
		defer func() {
			var joinInstead *ErrJoinAsClient
			if err != nil && !errors.As(err, &joinInstead) {
				giveBack(claim.Session.PIN)
			}
		}()
	}
	pin = claim.Session.PIN
	if err := controlplane.ValidatePIN(pin); err != nil {
		return nil, fmt.Errorf("control plane returned an invalid pin %q: %w", pin, err)
	}
	if stack == nil && claim.Session.Stack != nil {
		stack = ProjectStack(claim.Session.Stack.Runtime)
	}
	paths := session.ForPin(pin)
	if err := os.MkdirAll(paths.Root, 0o755); err != nil {
		return nil, err
	}
	standup, err := session.BeginStandup(pin, standupRole(opt), "")
	if err != nil {
		return nil, err
	}
	defer standup.Release()
	if claim.JoinOnly {
		return nil, &ErrJoinAsClient{Message: claim.Message, Session: claim.Session}
	}
	if claim.Takeover {
		log.Infof("took over serving %s at generation %d — the member that served it before stands down", pin, claim.Session.Generation)
	}
	if claim.Created {
		log.Infof("session minted as %s", pin)
	}

	var host *canonical.Host
	switch {
	case session.IsBareRepo(paths.Main):
		log.Infof("resuming from this machine's copy of main for %s at %s", pin, paths.Main)
		host, err = canonical.OpenAt(paths.Main, paths.Checkout, pin)
		if err == nil {
			err = host.EnsureWork(ctx)
		}
	case opt.SeedURL != "":
		log.Infof("seeding main for %s from %s", pin, opt.SeedURL)
		host, err = SeedFromRemote(ctx, paths, pin, opt.SeedURL)
	default:
		host, err = seedFromLiveReplica(ctx, client, pin, claim.MemberID, paths, "", log)
		if err != nil {
			return nil, err
		}
		if host == nil {
			log.Infof("starting main for %s at %s", pin, paths.Main)
			host, err = canonical.CreateAt(ctx, paths.Main, paths.Checkout, pin)
		}
	}
	if err != nil {
		log.Errorf("could not set up main for %s: %v", pin, err)
		return nil, err
	}
	if opt.SeedDir != "" {
		if err := SeedFromDir(ctx, host, opt.SeedDir); err != nil {
			_ = host.Close(ctx)
			return nil, err
		}
	}
	if err := RequireHistory(ctx, host); err != nil {
		_ = host.Close(ctx)
		return nil, err
	}
	host.Bind = bind
	var sessNet *gitserver.SessionNet
	if sn, err := sessionNetFor(ctx, claim.Session, bind, client.HolderTicket(claim.Session.PIN, "git")); err != nil {
		log.Warnf("not joining the session network: %v — clients must reach %s directly", err, bind)
	} else if sn != nil {
		host.Session = sn
		sessNet = sn
	}
	gitURL, err := host.StartServer()
	if err != nil && opt.Takeover && sessNet != nil && errors.Is(err, sessionnet.ErrHolderBusy) {
		gitURL, err = WaitForIncumbentToStandDown(ctx, log, "git", host.StartServer, time.Duration(controlplane.DefaultLeaseTTL)*time.Second)
	}
	if err != nil {
		_ = host.Close(ctx)
		return nil, fmt.Errorf("serve session git for %s: %w", pin, err)
	}
	log.Infof("serving session git at %s", gitURL)
	if sessionURL := host.SessionRemoteURL(); sessionURL != "" {
		log.Infof("session git also reachable at %s (session network — no direct route needed)", sessionURL)
		gitURL = sessionURL
	}
	if remoteControl && netbind.LoopbackURL(gitURL) {
		log.Errorf("git endpoint %s is loopback but the control plane %s is remote: clients on other machines will fail to clone. The plain listener is always loopback — this session needs a relay (BindForControl publishes a direct address when something routable exists).", gitURL, client.Base)
	}

	if opt.Brief != "" {
		if err := conductor.WriteBrief(ctx, host, sbGit.SessionIdentity("club", pin), opt.Brief); err != nil {
			log.Warnf("could not record the brief on main (the setup role has nothing to act on): %v", err)
		} else {
			log.Infof("brief recorded on main: %s", opt.Brief)
		}
	}

	if err := conductor.WriteContracts(ctx, host, sbGit.SessionIdentity("club", pin)); err != nil {
		log.Warnf("could not record the agent contracts on main (clients still get them locally): %v", err)
	}

	if err := host.SyncWorkToMain(ctx); err != nil {
		log.Warnf("could not refresh the demo mirror after recording session files: %v", err)
	}

	gen := claim.Session.Generation
	_ = syncengine.SaveCursors(paths.Cursors, syncengine.Cursors{Endpoint: gitURL, Generation: gen})

	mirrorURL := opt.MirrorURL
	if mirrorURL == "" {
		if sess, err := client.Session(ctx, pin); err == nil {
			// raw endpoint ok: mirror is a GitHub (or similar) HTTPS URL published
			if ep, ok := sess.Endpoints[controlplane.EndpointMirror]; ok {
				mirrorURL = durability.RequestedURL(ep)
			}
		}
	}

	if err := announceEndpoints(ctx, client, pin, gen, gitURL, host.Srv.SessionDirect(), mirrorURL); err != nil {
		if errors.Is(err, controlplane.ErrDemoted) {
			_ = host.Close(ctx)
			return nil, &ErrJoinAsClient{
				Message: fmt.Sprintf("session %s moved while announcing — joining as a client", pin),
			}
		}
		var lost *mirrorNotRecordedError
		if errors.As(err, &lost) {
			_ = host.Close(ctx)
			return nil, err
		}
		log.Warnf("announce endpoints: %v", err)
	}

	branch := "client/" + name
	if err := ensureClientTree(ctx, host, gitURL, paths, branch, name, pin, gen); err != nil {
		log.Warnf("could not set up the work tree at %s (git is still served): %v", paths.Work, err)
		branch = ""
	} else {
		log.Debugf("client dev tree ready at %s on %s", paths.Work, branch)
	}

	meta := session.Session{
		PIN:             pin,
		Role:            standupRole(opt),
		Branch:          branch,
		HostOverlayAddr: "club-" + pin + ".host",
		Capability:      detect.Probe(),
	}
	if err := meta.Save(); err != nil {
		_ = host.Close(ctx)
		return nil, err
	}
	workTree := host.Work
	if branch != "" {
		workTree = paths.Work
	}
	if err := standup.Ready(meta, workTree); err != nil {
		log.Warnf("could not mark %s ready: %v", pin, err)
	}

	logs := &devserver.LogBuffer{}
	if host.Srv != nil {
		host.Srv.Logs = logs.String
		host.Srv.LogsSelect = func(stream, phase string) string {
			return logs.Select(devserver.Stream(stream), devserver.Phase(phase))
		}
		host.Srv.LogsSince = logs.Since
		host.Srv.LogsSubscribe = logs.Subscribe
	}
	declared := runfile.ReadFromMain(ctx, host)
	installCmd := runfile.Resolve(opt.InstallCommand, declared.Install, nil)
	devCmd := runfile.Resolve(opt.DevCommand, declared.Dev, nil)
	if len(opt.DevCommand) == 0 && len(declared.Dev) > 0 {
		log.Infof("dev command from the project itself (%s): %s", runfile.Path, devserver.CommandText(devCmd))
	} else if len(opt.DevCommand) > 0 || len(opt.InstallCommand) > 0 {
		if err := runfile.Commit(ctx, host, sbGit.SessionIdentity("club", pin), installCmd, devCmd); err != nil {
			log.Warnf("could not record %s (whoever runs the dev server next will re-detect): %v", runfile.Path, err)
		}
	}
	dev := &devserver.Supervisor{WorkDir: host.Work, Logs: logs}
	if opt.BoxBoot {
		dev.FixedPort = devserver.DefaultPort
	}

	id := sbGit.SessionIdentity("club", pin)
	brains := resolveBrains(opt, log)
	var hName string
	for _, role := range fleetRoles {
		if b := brains[role]; b != nil {
			hName = string(b.Name)
			break
		}
	}
	conducts := !opt.ServeOnly && memberRole != controlplane.RoleBox && hName != ""
	if !conducts && !opt.ServeOnly {
		log.Warnf("%s", NoConductorWarning)
	}
	mirror := &durability.Mirror{
		Bare: host.Bare, Config: durability.LoadConfig(mirrorURL),
		LogPath: filepath.Join(paths.Root, "mirror.log"),
		OnStatus: func(kind string, payload map[string]any) {
			client.PublishEventBestEffort(context.Background(), pin, kind, payload)
		},
	}
	if mirror.Enabled() {
		log.Infof("durability mirror enabled → %s", mirror.Config.RemoteURL)
	}
	merger := &conductor.Merger{Host: host, ID: id, Resolve: conductor.HarnessResolver(brains[roleMerger]), Agent: conductor.HarnessJobAgent(ctx, brains[roleMerger]), Harness: harnessName(brains[roleMerger]), Control: client, PIN: pin, Mirror: mirror}
	rt := &runtime.Reconciler{WorkDir: host.Work, Dev: dev, Control: client, PIN: pin, Generation: gen, SessionNetwork: sessNet != nil}
	watcher := &conductor.ErrorWatcher{Host: host, Logs: logs, ID: id, Fix: conductor.HarnessFixer(brains[roleWatcher]), Agent: conductor.HarnessJobAgent(ctx, brains[roleWatcher]), Harness: harnessName(brains[roleWatcher]), Control: client, PIN: pin,
		Health: conductor.HTTPHealthDynamic(func(context.Context) string { return rt.DevURL() })}
	setup := &conductor.Setup{
		Host: host, ID: id, Agent: conductor.HarnessScaffolder(brains[roleSetup]), Login: conductor.HarnessLogin(brains[roleSetup]),
		Harness: harnessName(brains[roleSetup]), Control: client, PIN: pin,
	}
	PublishAgents(ctx, client, pin, opt)
	fleet := &conductor.Fleet{
		Roles:    []conductor.Role{merger},
		Detached: []conductor.Role{setup, watcher},
		After:    []conductor.Role{rt},
	}

	role := memberRole
	memberID := claim.MemberID
	if memberID == "" {
		var err error
		memberID, err = client.JoinMember(ctx, pin, controlplane.MemberJoinRequest{
			Name: name, Role: role, Branch: branch, Machine: hostname,
			Harness: hName, Capability: controlplane.CapFromProfile(detect.Probe()),
		})
		if err != nil {
			log.Warnf("member join: %v", err)
		}
	} else {
		if err := client.Heartbeat(ctx, pin, memberID, controlplane.MemberUpdate{
			Branch: branch, Harness: hName, Role: role,
			Capability: controlplane.CapFromProfile(detect.Probe()),
		}); err != nil {
			log.Warnf("member update after claim: %v", err)
		}
	}

	r = &Running{
		PIN: pin, Host: host, Fleet: fleet, Runtime: rt, Dev: dev,
		Control: client, GitURL: gitURL, GitDirect: host.Srv.SessionDirect(),
		DemoURL:    "file://" + host.Work,
		ControlURL: client.Base, MemberID: memberID,
		WorkDir: workTree, Branch: branch, Machine: hostname,
		InstallCommand: installCmd, Mirror: mirror, Stack: stack,
		logs:   logs,
		log:    log,
		stopHB: make(chan struct{}), demoted: make(chan struct{}),
		sessionNet: sessNet, bind: bind, conducts: conducts,
	}
	r.gen.Store(int64(gen))

	if memberID != "" {
		meta.MemberID = memberID
		_ = meta.Save()
	}
	r.Placement = &placement.Loop{
		Control: client, PIN: pin, MemberID: memberID, Name: name, Machine: hostname,
		Stop: func(ctx context.Context, service string) error {
			if service == controlplane.ServiceDev {
				r.stopDevHolder()
			}
			if service == controlplane.ServiceGit {
				r.stopGitHolder()
			}
			return nil
		},
		OnChange: func(service, detail string) { log.Infof("placement: %s %s", service, detail) },
		Start: func(ctx context.Context, service string) error {
			switch service {
			case controlplane.ServiceGit:
				return r.startGitHolder()
			case controlplane.ServiceDev:
				r.startDevHolder(ctx, log)
				if r.Runtime != nil {
					r.Runtime.AnnounceDev(ctx)
				}
			}
			return nil
		},
		Serves: func(service string) bool {
			switch service {
			case controlplane.ServiceGit:
				return true
			case controlplane.ServiceDev:
				return r.Dev != nil && len(r.Dev.Command) > 0
			case controlplane.ServiceConductor:
				return r.conducts
			}
			return false
		},
	}
	r.claimServedLeases(ctx, opt)
	if opt.ServeOnly {
		host.Srv.AllowPause(r.stillHoldsGit)
	}

	if len(installCmd) > 0 || len(devCmd) > 0 {
		if err := r.StartDev(ctx, installCmd, devCmd); err != nil {
			_ = host.Close(ctx)
			return nil, err
		}
	}
	r.Control.Watch(ctx, pin)
	if r.MemberID != "" {
		r.Outbox = controlplane.NewOutbox(r.Control, pin, r.MemberID)
		r.Control.RegisterOutbox(pin, r.Outbox)
		if r.Placement != nil {
			r.Placement.Outbox = r.Outbox
		}
	}
	r.startHeartbeat(ctx, logs)
	if opt.BoxBoot {
		r.startExecHolder(ctx, log)
		if telemetry.BoxManaged() {
			reporter := &boxwatch.Reporter{Send: func(ctx context.Context, rep controlplane.BoxReport) error {
				return r.Control.ReportBox(ctx, pin, rep)
			}}
			sampler := &telemetry.BoxSampler{
				GitPushes: func() int64 {
					if r.Host == nil || r.Host.Srv == nil {
						return 0
					}
					return r.Host.Srv.Pushes()
				},
				Observe: func(o telemetry.Observation) { reporter.Observe(ctx, o) },
			}
			go sampler.Run(ctx)
			log.Infof("managed box: recording what this box is doing every %s (%s=on)", telemetry.BoxSampleEvery, telemetry.EnvBoxManaged)
		}
	}
	return r, nil
}

func (r *Running) AdoptDeclaredRun(ctx context.Context) error {
	if r.Dev != nil && len(r.Dev.Command) > 0 {
		return nil
	}
	declared := runfile.ReadFromMain(ctx, r.Host)
	if len(declared.Dev) == 0 {
		return nil
	}
	log := r.log
	if log == nil {
		log = logx.New("serve")
	}
	log.Infof("the project now declares its own run commands (%s) — installing and supervising: %s",
		runfile.Path, devserver.CommandText(declared.Dev))
	return r.StartDev(ctx, runfile.Resolve(r.InstallCommand, declared.Install, nil), declared.Dev)
}

func (r *Running) StartDev(ctx context.Context, install, dev []string) error {
	log := r.log
	if log == nil {
		log = logx.New("serve")
	}
	if len(install) > 0 || len(dev) > 0 {
		cmd := install
		if len(cmd) == 0 {
			cmd = devserver.DetectInstall(r.Host.Work)
		}
		if len(cmd) > 0 {
			log.Infof("installing deps: %s (in %s)", devserver.CommandText(cmd), r.Host.Work)
			if err := devserver.Install(ctx, r.Host.Work, cmd,
				r.logs.Writer(devserver.StreamStderr, devserver.PhaseInstall)); err != nil {
				if ctx.Err() != nil {
					return fmt.Errorf("install interrupted: %w", ctx.Err())
				}
				log.Warnf("install failed (continuing): %v", err)
			}
		}
		r.InstallCommand = cmd
	}
	if len(dev) == 0 {
		return nil
	}
	r.Dev.Command = dev
	if err := r.Dev.Start(ctx); err != nil {
		log.Warnf("dev server did not start (continuing): %v", err)
		return nil
	}
	if !r.Dev.WaitingForPort() {
		log.Infof("dev server started: %s (in %s)", devserver.CommandText(dev), r.Host.Work)
		go watchDevStartup(ctx, r.Dev, dev, r.logs, log)
	}
	r.startDevHolder(ctx, log)
	r.publishSiteURL(ctx, log)
	if r.Runtime != nil {
		r.Runtime.AnnounceDev(ctx)
	}
	return nil
}

func (r *Running) publishSiteURL(ctx context.Context, log *logx.Logger) {
	url := ""
	if r.sessionNet != nil {
		var ticket func(string) (string, error)
		if r.Control != nil {
			ticket = r.Control.DialTicket(r.PIN)
		}
		u, err := sessionnet.LocalURL(ctx, sessionnet.FormatURL(r.PIN, "dev", ""), r.sessionNet.Relay, r.sessionNet.Key, nil, ticket)
		if err != nil {
			log.Warnf("no stable local address for the session site: %v", err)
		}
		url = u
	}
	if url == "" {
		if port := r.Dev.Port(); port > 0 {
			url = fmt.Sprintf("http://127.0.0.1:%d", port)
		}
	}
	if url == "" {
		return
	}
	if err := session.PublishDevURL(r.PIN, url); err != nil {
		log.Warnf("could not publish the dev URL for `club site`: %v", err)
	}
}

func (r *Running) KeepDevAlive(ctx context.Context, mainAdvanced bool) {
	if r.Dev == nil {
		return
	}
	if mainAdvanced {
		r.Dev.ClearGiveUp()
	}
	r.healDevHolder(ctx)
	if r.Dev.Running() && r.Runtime != nil {
		r.Runtime.AnnounceDev(ctx)
	}
	if !r.Dev.NeedsRestart() {
		return
	}
	log := r.log
	if log == nil {
		log = logx.New("serve")
	}
	command := devserver.CommandText(r.Dev.Command)
	lasted := r.Dev.RanFor().Round(time.Millisecond)
	waited := r.Dev.WaitingForPort()
	err := r.Dev.Restart(ctx)
	switch {
	case err == nil && waited:
		if r.Dev.Running() {
			if r.Runtime != nil {
				r.Runtime.AnnounceDev(ctx)
			}
			go watchDevStartup(ctx, r.Dev, r.Dev.Command, r.devLogs(), log)
		}
	case errors.Is(err, devserver.ErrFinishes):
		msg := fmt.Sprintf("dev command %q exited cleanly after %s, twice in a row: this project's dev command finishes on its own, "+
			"so club is not restarting it. club runs dev as a long-running server; leave dev unset if it has no server "+
			"(a game, a mobile app, a CLI). The next commit on main gives it another go.", command, lasted)
		log.Warnf("%s", msg)
		r.writeDevLog("club: " + msg)
	case errors.Is(err, devserver.ErrGaveUp):
		msg := fmt.Sprintf("dev server %q exited immediately %d times in a row — not restarting it again. "+
			"Fix the command (or the project) and merge; the next commit on main gives it another go. Its last output:\n%s",
			command, r.Dev.ShortExits(), r.logTail(20))
		log.Errorf("%s", msg)
		r.writeDevLog("club: " + msg)
	case err != nil:
		log.Warnf("dev server %q could not be restarted: %v", command, err)
	default:
		msg := fmt.Sprintf("dev server %q had exited after %s — restarted it (attempt %d)",
			command, lasted, r.Dev.ShortExits())
		log.Infof("%s", msg)
		r.writeDevLog("club: " + msg)
		if r.Runtime != nil {
			r.Runtime.AnnounceDev(ctx)
		}
		go watchDevStartup(ctx, r.Dev, r.Dev.Command, r.devLogs(), log)
	}
}

func (r *Running) writeDevLog(line string) {
	if b := r.devLogs(); b != nil {
		b.WriteLine(devserver.StreamClub, devserver.PhaseDev, line)
	}
}

func (r *Running) devLogs() *devserver.LogBuffer {
	if r.logs != nil {
		return r.logs
	}
	if r.Dev != nil {
		return r.Dev.Logs
	}
	return nil
}

func (r *Running) logTail(n int) string {
	if b := r.devLogs(); b != nil {
		return b.Tail(n)
	}
	return ""
}

func watchDevStartup(ctx context.Context, dev *devserver.Supervisor, command []string, logs *devserver.LogBuffer, log *logx.Logger) {
	select {
	case <-ctx.Done():
		return
	case <-dev.Done():
	}
	err := dev.Err()
	if err == nil {
		return
	}
	log.Warnf("dev server %q exited after %s: %v — nothing will answer on its port. Its last output:\n%s",
		strings.Join(command, " "), dev.RanFor().Round(time.Millisecond), err, logs.Tail(20))
}

func announceEndpoints(ctx context.Context, client *controlplane.Client, pin string, gen int, gitURL, gitDirect, mirrorURL string) error {
	gh, gp := splitURL(gitURL)
	if err := client.PutEndpoint(ctx, pin, controlplane.EndpointGit, controlplane.EndpointPut{
		URL: gitURL, Host: gh, Port: gp, Direct: gitDirect, Source: "host", Generation: gen,
	}); err != nil {
		return err
	}
	logsURL := LogsURLFromGit(gitURL)
	if logsURL != "" {
		if err := client.PutEndpoint(ctx, pin, controlplane.EndpointLogs, controlplane.EndpointPut{
			URL: logsURL, Generation: gen, Source: "host",
		}); err != nil {
			return err
		}
	}
	if cfg := durability.LoadConfig(mirrorURL); cfg.RemoteURL != "" {
		recorded, err := durability.NormalizeRemoteURL(cfg.RemoteURL)
		if err != nil {
			return &mirrorNotRecordedError{url: cfg.RemoteURL, err: err}
		}
		if err := client.PutEndpoint(ctx, pin, controlplane.EndpointMirror, controlplane.EndpointPut{
			URL: recorded, Generation: gen, Source: durability.SourceRequested,
		}); err != nil {
			if errors.Is(err, controlplane.ErrDemoted) {
				return err
			}
			return &mirrorNotRecordedError{url: recorded, err: err}
		}
	}
	return nil
}

type mirrorNotRecordedError struct {
	url string
	err error
}

func (e *mirrorNotRecordedError) Error() string {
	return fmt.Sprintf("the session mirror %s was asked for and could not be recorded: %v", e.url, e.err)
}

func (e *mirrorNotRecordedError) Unwrap() error { return e.err }

func (r *Running) startHeartbeat(ctx context.Context, logs *devserver.LogBuffer) {
	r.heartbeats.Add(1)
	go func() {
		defer r.heartbeats.Done()
		r.heartbeat(ctx, logs)
	}()
}

func (r *Running) heartbeat(ctx context.Context, logs *devserver.LogBuffer) {
	t := time.NewTicker(controlplane.MemberCycle)
	defer t.Stop()
	log := logx.New("serve")
	admissionLog := &admission.Log{Control: r.Control, PIN: r.PIN}
	updates := r.Control.Updates(r.PIN)
	for {
		select {
		case <-r.stopHB:
			return
		case <-ctx.Done():
			return
		case u, ok := <-updates:
			if !ok {
				updates = nil
				continue
			}
			admissionLog.Stream(u.Events)
		case <-t.C:
			if !r.Control.StreamLive(r.PIN) {
				admissionLog.Poll(ctx)
			}
			r.Control.FlushBuffer(context.Background())
			hbCtx, cancel := context.WithTimeout(context.Background(), controlplane.MemberCycle)
			err := r.cycle(hbCtx)
			cancel()
			if errors.Is(err, controlplane.ErrDemoted) {
				if gen, ok := r.adoptCutoverOntoSelf(context.Background()); ok {
					log.Infof("generation advanced to %d by a cutover that left this machine serving git — continuing", gen)
					continue
				}
				log.Warnf("the session's git moved on past generation %d — this machine stops serving it", r.Generation())
				r.stopHosting("moved")
				return
			}
			if errors.Is(err, controlplane.ErrNoSession) || errors.Is(err, controlplane.ErrUnauthorized) {
				log.Warnf("session %s ended — stopping (%v); this machine's copy of main is still at %s",
					r.PIN, err, r.Host.Bare)
				r.stopHosting("expired")
				return
			}
			if err != nil {
				log.Warnf("member cycle: %v", err)
			} else {
				log.Infof("member cycle — git endpoint %s (gen %d)", r.GitURL, r.Generation())
			}
			_ = logs
		}
	}
}

func (r *Running) cycle(ctx context.Context) error {
	if r.Outbox == nil {
		if r.Placement == nil || r.Placement.HoldsService(controlplane.ServiceGit) {
			err := r.Control.PutEndpoint(ctx, r.PIN, controlplane.EndpointGit, controlplane.EndpointPut{
				URL: r.GitURL, Direct: r.GitDirect, Generation: r.Generation(), Source: "host-heartbeat",
			})
			if err != nil {
				return err
			}
			r.stoppedGitPublish.Store(false)
		} else if !r.stoppedGitPublish.Swap(true) {
			logx.New("serve").Infof("%s: no longer hold git — stopping endpoint publication", r.PIN)
		}
		if r.MemberID != "" {
			_ = r.Control.Heartbeat(ctx, r.PIN, r.MemberID, r.mainHere(ctx))
		}
		return nil
	}
	r.Outbox.SetGeneration(r.Generation())
	r.Outbox.SetMember(r.mainHere(ctx))
	if r.Placement == nil || r.Placement.HoldsService(controlplane.ServiceGit) {
		r.Outbox.SetEndpoint(controlplane.EndpointGit, controlplane.EndpointPut{
			URL: r.GitURL, Direct: r.GitDirect, Generation: r.Generation(), Source: "host-heartbeat",
		})
		r.stoppedGitPublish.Store(false)
	} else if !r.stoppedGitPublish.Swap(true) {
		logx.New("serve").Infof("%s: no longer hold git — stopping endpoint publication", r.PIN)
	}
	if r.Placement != nil {
		for _, svc := range controlplane.Services {
			if r.Placement.HoldsService(svc) {
				r.Outbox.Hold(svc)
			}
		}
	}
	res, err := r.Outbox.Flush(ctx)
	if err != nil {
		return err
	}
	if res.Conflict {
		return controlplane.ErrDemoted
	}
	if r.Placement != nil {
		r.Placement.ApplyLost(ctx, res.Lost)
	}
	return nil
}

func (r *Running) mainHere(ctx context.Context) controlplane.MemberUpdate {
	if r.Host == nil {
		return controlplane.MemberUpdate{}
	}
	sha, height, err := r.Host.MainHead(ctx)
	if err != nil {
		return controlplane.MemberUpdate{}
	}
	return controlplane.MemberUpdate{MainMirrorSHA: sha, MainMirrorHeight: height}
}

func (r *Running) adoptCutoverOntoSelf(ctx context.Context) (int, bool) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	sess, err := r.Control.Session(ctx, r.PIN)
	if err != nil {
		return 0, false
	}
	if sess.Generation <= r.Generation() || sess.HostMachine != r.Machine {
		return 0, false
	}
	// raw endpoint ok: compared against the string this host itself published.
	ep, ok := sess.Endpoints[controlplane.EndpointGit]
	if !ok || !sameURL(ep.URL, r.GitURL) || ep.Source != "cutover" {
		return 0, false
	}
	r.gen.Store(int64(sess.Generation))
	if r.Runtime != nil {
		r.Runtime.SetGeneration(sess.Generation)
	}
	_ = syncengine.SaveCursors(session.ForPin(r.PIN).Cursors, syncengine.Cursors{
		Endpoint: r.GitURL, Generation: sess.Generation,
	})
	return sess.Generation, true
}

func sameURL(a, b string) bool {
	return strings.TrimRight(a, "/") == strings.TrimRight(b, "/")
}

func (r *Running) Demoted() <-chan struct{} { return r.demoted }

const NoConductorWarning = "No Claude Code, Codex or Grok is logged in on this machine, so it will not run the conductor: " +
	"no setup agent, no AI merges, no error-watcher. If a member with a logged-in harness joins, the conductor moves to them. " +
	"Until then clean merges still land, and a conflicting sync is refused until its member syncs again and resolves it."

func (r *Running) Conducts() bool { return r.conducts }

func (r *Running) FleetRunsHere(ctx context.Context) bool {
	if r.Placement != nil && r.Placement.HoldsService(controlplane.ServiceConductor) {
		return true
	}
	if r.Control == nil {
		return true
	}
	sess, err := r.Control.Session(ctx, r.PIN)
	if err != nil && sess.PIN == "" {
		return true
	}
	l, ok := sess.Leases[controlplane.ServiceConductor]
	return !ok || !l.Live(time.Now()) || l.Owner == r.MemberID
}

func ensureClientTree(ctx context.Context, host *canonical.Host, gitURL string, paths session.Paths, branch, name, pin string, gen int) error {
	id := sbGit.SessionIdentity(name, pin)
	if _, err := os.Stat(filepath.Join(paths.Work, ".git")); err == nil {
		return contracts.Install(paths.Work, pin)
	}
	_ = host.CreateClientBranch(ctx, branch)
	if err := syncengine.CloneClient(ctx, host.Bare, paths.Work, branch, id); err != nil {
		return err
	}
	if err := contracts.Install(paths.Work, pin); err != nil {
		return err
	}
	_ = syncengine.SaveCursors(paths.Cursors, syncengine.Cursors{Endpoint: gitURL, Generation: gen})
	return nil
}

func (r *Running) stillHoldsGit(ctx context.Context) bool {
	_, err := r.Control.RenewLease(ctx, r.PIN, controlplane.LeaseRequest{
		Service: controlplane.ServiceGit, MemberID: r.MemberID, Machine: r.Machine,
		TTLSeconds: controlplane.DefaultLeaseTTL,
	})
	return err == nil
}

func (r *Running) claimServedLeases(ctx context.Context, opt Options) {
	services := []string{controlplane.ServiceGit}
	if len(r.Dev.Command) > 0 {
		services = append(services, controlplane.ServiceDev)
	}
	if r.conducts {
		services = append(services, controlplane.ServiceConductor)
	}
	for _, svc := range services {
		if err := r.Placement.Adopt(ctx, svc); err != nil {
			logx.New("serve").Warnf("%s is held by another member, so it stays there: %v", svc, err)
		}
	}
}

func (r *Running) Close(ctx context.Context) error {
	select {
	case <-r.stopHB:
	default:
		close(r.stopHB)
	}
	r.heartbeats.Wait()
	if r.Control != nil {
		r.Control.CloseWatch(r.PIN)
		r.Control.UnregisterOutbox(r.PIN)
	}
	if r.Placement != nil {
		r.Placement.ReleaseAll(context.Background())
	}
	if r.MemberID != "" && r.Control != nil {
		if err := r.Control.Leave(context.Background(), r.PIN, r.MemberID); err != nil {
			logx.New("serve").Warnf("could not tell session %s that you left, so the others may still see you in it: %v", r.PIN, err)
		}
	}
	r.stopDevHolder()
	r.stopExecHolder()
	r.Mirror.Close()
	_ = r.Dev.Stop()
	_ = session.ClearLive(r.PIN)
	return r.Host.Close(ctx)
}

func (r *Running) startDevHolder(ctx context.Context, log *logx.Logger) {
	if r.sessionNet == nil || r.Runtime == nil {
		return
	}
	r.devHolderM.Lock()
	defer r.devHolderM.Unlock()
	if r.devHolder != nil {
		return
	}
	if r.Dev.Port() <= 0 {
		log.Warnf("dev server is not on the session network — it has no port yet")
		return
	}
	opt := devserver.HolderOptions{
		Relay: r.sessionNet.Relay, PIN: r.PIN, Key: r.sessionNet.Key, Port: r.Dev.Port,
	}
	if r.Control != nil {
		opt.Ticket = r.Control.HolderTicket(r.PIN, "dev")
	}
	if r.sessionNet.Direct {
		if dln, advHost, err := netbind.ListenAdvertise(r.bind, 0); err == nil {
			opt.DirectListener = dln
			opt.DirectAdvertise = net.JoinHostPort(advHost, strconv.Itoa(dln.Addr().(*net.TCPAddr).Port))
		} else {
			log.Debugf("no direct listener for the dev server: %v", err)
		}
	}
	h, err := devserver.StartHolder(context.WithoutCancel(ctx), opt)
	if errors.Is(err, sessionnet.ErrHolderBusy) {
		log.Debugf("dev server not on the session network yet — the previous dev holder is still registered; retrying")
		return
	}
	if err != nil {
		log.Warnf("dev server not published on the session network: %v", err)
		return
	}
	r.devHolder = h
	r.Runtime.SetSessionDev(h.URL(), h.Direct())
	r.Runtime.AnnounceDev(ctx)
}

func (r *Running) healDevHolder(ctx context.Context) {
	if r.sessionNet == nil || r.Placement == nil || !r.Placement.HoldsService(controlplane.ServiceDev) || !r.Dev.Running() {
		return
	}
	r.devHolderM.Lock()
	have := r.devHolder != nil
	r.devHolderM.Unlock()
	if have {
		return
	}
	log := r.log
	if log == nil {
		log = logx.New("serve")
	}
	r.startDevHolder(ctx, log)
}

func (r *Running) stopDevHolder() {
	r.devHolderM.Lock()
	h := r.devHolder
	r.devHolder = nil
	r.devHolderM.Unlock()
	if h == nil {
		return
	}
	_ = h.Close()
	if r.Runtime != nil {
		r.Runtime.SetSessionDev("", "")
	}
}

func (r *Running) stopGitHolder() {
	if r.Host == nil || r.Host.Srv == nil {
		return
	}
	r.Host.Srv.UnpublishSession()
	if strings.HasPrefix(r.GitURL, "club://") {
		r.GitURL = r.Host.RemoteURL()
	}
	r.GitDirect = ""
	log := r.log
	if log == nil {
		log = logx.New("serve")
	}
	log.Infof("no longer publishing git on the session network — lease moved")
}

func (r *Running) startGitHolder() error {
	if r.sessionNet == nil || r.Host == nil || r.Host.Srv == nil {
		return nil
	}
	if err := r.Host.Srv.PublishSession(); err != nil {
		return err
	}
	if u := r.Host.SessionRemoteURL(); u != "" {
		r.GitURL = u
	}
	r.GitDirect = r.Host.Srv.SessionDirect()
	return nil
}

func (r *Running) startExecHolder(ctx context.Context, log *logx.Logger) {
	if r.sessionNet == nil || r.Host == nil {
		return
	}
	r.execHolderM.Lock()
	defer r.execHolderM.Unlock()
	if r.execHolder != nil {
		return
	}
	h, err := boxexec.StartHolder(context.WithoutCancel(ctx), boxexec.HolderOptions{
		Relay:   r.sessionNet.Relay,
		PIN:     r.PIN,
		Key:     r.sessionNet.Key,
		WorkDir: r.Host.Work,
		Ticket: func() (string, error) {
			if r.Control == nil {
				return "", nil
			}
			return r.Control.HolderTicket(r.PIN, boxexec.Service)()
		},
		OnShutdown: func() {
			r.stopHosting("box removed")
		},
	})
	if err != nil {
		log.Warnf("box exec not published on the session network: %v", err)
		return
	}
	r.execHolder = h
	log.Infof("box exec published on the session network for %s", r.PIN)
}

func (r *Running) stopExecHolder() {
	r.execHolderM.Lock()
	h := r.execHolder
	r.execHolder = nil
	r.execHolderM.Unlock()
	if h != nil {
		_ = h.Close()
	}
}

func ShareBlock(pin string) string {
	return fmt.Sprintf("session live. share with your team:\n\n"+
		"    club join %s\n"+
		"    curl -fsSL %s/%s | sh    # for anyone without club yet\n\n",
		pin, strings.TrimSuffix(update.SiteURL, "/"), pin)
}

func (r *Running) PrintJoin() string {
	return fmt.Sprintf("%s\n\n%sdemo url:  %s\ngit:       %s\ncontrol:   %s\n",
		startLine(r.Stack), ShareBlock(r.PIN), r.DemoURL, r.GitURL, r.ControlURL)
}

func startLine(stack *controlplane.StackInfo) string {
	if stack == nil || stack.Runtime == "" {
		return "starting session"
	}
	rt := stack.Runtime
	if stack.Version != "" {
		rt += " " + stack.Version
	}
	if stack.PkgMgr != "" {
		rt += " + " + stack.PkgMgr
	}
	return "project: " + rt + " — starting session"
}

func NewPIN() (string, error) { return controlplane.MintPIN() }

func SeedFromDir(ctx context.Context, host *canonical.Host, dir string) error {
	id := sbGit.SessionIdentity("club", host.PIN)
	if err := canonical.PreflightSeedDir(dir); err != nil {
		return err
	}
	if err := canonical.CopyTree(dir, host.Work); err != nil {
		return err
	}
	c := &sbGit.Cmd{Dir: host.Work, Env: id.EnvVars()}
	if err := c.Run(ctx, "add", "-A"); err != nil {
		return err
	}
	status, _ := c.Output(ctx, "status", "--porcelain")
	if status == "" {
		return nil
	}
	if err := c.Run(ctx, "commit", "-m", "seed from "+filepath.Base(dir)); err != nil {
		return err
	}
	return c.Run(ctx, "push", "origin", "main")
}

func reseedSource(ctx context.Context, client *controlplane.Client, pin, self string, log *logx.Logger) (string, string, error) {
	sess, err := client.Session(ctx, pin)
	if err != nil {
		return "", "", fmt.Errorf("no copy of main on disk for %s and the control plane could not say whether the session has any: %w", pin, err)
	}
	hadHistory := sess.Convergence != nil && sess.Convergence.MainSHA != ""
	var freshest *controlplane.Member
	for i := range sess.Members {
		m := &sess.Members[i]
		if m.MainMirrorHeight == 0 && m.MainMirrorSHA == "" {
			continue
		}
		hadHistory = true
		if m.ID == self || !m.Online || m.State == controlplane.MemberLeft {
			continue
		}
		if freshest == nil || m.MainMirrorHeight > freshest.MainMirrorHeight {
			freshest = m
		}
	}
	if !hadHistory {
		return "", "", nil
	}
	if freshest == nil {
		return "", "", fmt.Errorf("no copy of main on disk for %s and no live member holds one — "+
			"this session's code is gone from every machine that is still here. Nothing was published: "+
			"a fresh empty main would look healthy and serve nobody's work", pin)
	}
	who := fmt.Sprintf("%s (height %d)", freshest.Name, freshest.MainMirrorHeight)
	url, err := client.EndpointURL(ctx, pin, controlplane.EndpointGit)
	if err != nil {
		return "", who, fmt.Errorf("no copy of main on disk for %s and the session's git endpoint could not be resolved to seed from "+
			"(%s holds the freshest replica at height %d): %w", pin, freshest.Name, freshest.MainMirrorHeight, err)
	}
	log.Infof("%s: seeding from %s (freshest replica, height %d)", pin, freshest.Name, freshest.MainMirrorHeight)
	return url, who, nil
}

func recordFromBootOnwards(ctx context.Context, client *controlplane.Client, pin, memberID string, log *logx.Logger) {
	if memberID == "" {
		return
	}
	cycleCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := client.MemberSync(cycleCtx, pin, memberID, controlplane.MemberSync{WantSnapshot: true}); err != nil {
		log.Warnf("%s: this box could not run its first member cycle (%v) — it is booting anyway, and until it claims "+
			"nothing it logs will reach the session's telemetry", pin, err)
	}
}

func reportBoxBootFailure(ctx context.Context, client *controlplane.Client, pin, memberID string, cause error, log *logx.Logger) {
	var joinInstead *ErrJoinAsClient
	if errors.As(cause, &joinInstead) {
		return
	}
	log.Errorf("this box cannot serve %s and is stopping: %v", pin, cause)
	if memberID != "" {
		sayCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		if err := client.ReportBoxBootFailure(sayCtx, pin, memberID, cause.Error()); err != nil {
			log.Warnf("%s: the control plane was not told why this box could not boot (%v) — its record will say "+
				"provisioning until the provisioner's own deadline", pin, err)
		}
		cancel()
	}
	telemetry.StopMember()
}

// prepareTakeover copies main while the host still serves it, then has that
// host pause writes and catches up on every ref. The claim has to finish on
// claimCtx: after that the host may accept writes again.
func prepareTakeover(ctx context.Context, client *controlplane.Client, pin, seedURL string, log *logx.Logger) (claimCtx context.Context, done func(), err error) {
	nothing := func() {}
	paths := session.ForPin(pin)
	if !session.IsBareRepo(paths.Main) {
		var host *canonical.Host
		if seedURL == "" {
			host, err = seedFromLiveReplica(ctx, client, pin, session.ReadMemberID(pin), paths, "before taking over", log)
		} else {
			host, err = seedFromGiven(ctx, client, pin, seedURL, paths, log)
		}
		if err != nil || host == nil {
			return ctx, nothing, err
		}
	}

	sess, err := client.Session(ctx, pin)
	if err != nil {
		return ctx, nothing, fmt.Errorf("read session %s: %w", pin, err)
	}
	holder := sess.Leases[controlplane.ServiceGit]
	if !holder.Live(time.Now()) || holder.Owner == session.ReadMemberID(pin) {
		return ctx, nothing, nil
	}
	from, err := client.EndpointURL(ctx, pin, controlplane.EndpointGit)
	if err != nil {
		return ctx, nothing, err
	}

	claimCtx, done = context.WithTimeout(ctx, gitserver.ClaimWithin)
	token, err := gitserver.PauseWrites(claimCtx, from)
	if err != nil {
		done()
		if seedURL == "" {
			log.Warnf("%s could not pause writes, so work synced in the last few seconds may be missing until it is synced again: %v", holder.OwnerName, err)
			return ctx, nothing, nil
		}
		return ctx, nothing, CannotPause(holder.OwnerName, err)
	}
	log.Infof("%s paused writes — catching up before taking over", holder.OwnerName)
	if err := sbGit.Run(claimCtx, paths.Main, "fetch", "--quiet", "--prune", from, "+refs/*:refs/*"); err != nil {
		done()
		if rerr := gitserver.ResumeWrites(context.WithoutCancel(ctx), from, token); rerr != nil {
			log.Warnf("could not tell %s to accept writes again (it does by itself within a minute): %v", holder.OwnerName, rerr)
		}
		return ctx, nothing, fmt.Errorf("catch up with %s before taking over: %w", holder.OwnerName, err)
	}
	return claimCtx, done, nil
}

func CannotPause(holder string, err error) error {
	if errors.Is(err, gitserver.ErrCannotPause) {
		return fmt.Errorf("%s serves this session's git and can't hand it over without risking work. If it runs an older club, run `club update` there, restart club and try again; if it is a box of your own, `club box rm` it first", holder)
	}
	return fmt.Errorf("ask %s to pause writes: %w", holder, err)
}

func seedFromGiven(ctx context.Context, client *controlplane.Client, pin, seedURL string, paths session.Paths, log *logx.Logger) (*canonical.Host, error) {
	sess, err := client.Session(ctx, pin)
	if err != nil {
		return nil, fmt.Errorf("read session %s: %w", pin, err)
	}
	dial, err := client.Dialable(ctx, sess, seedURL)
	if err != nil {
		return nil, fmt.Errorf("reach %s: %w", seedURL, err)
	}
	log.Infof("copying main for %s from %s before taking over", pin, seedURL)
	host, err := SeedFromRemote(ctx, paths, pin, dial)
	if err != nil {
		return nil, err
	}
	if err := RequireHistory(ctx, host); err != nil {
		_ = os.RemoveAll(paths.Main)
		return nil, err
	}
	return host, nil
}

const BoxSeedWait = 8 * time.Minute

func seedFromLiveReplica(ctx context.Context, client *controlplane.Client, pin, self string, paths session.Paths, when string, log *logx.Logger) (*canonical.Host, error) {
	seedURL, freshest, err := reseedSource(ctx, client, pin, self, log)
	if err != nil || seedURL == "" {
		return nil, err
	}
	if when != "" {
		when = " " + when
	}
	log.Infof("no copy of main on disk for %s — copying it from the session's freshest member at %s%s", pin, seedURL, when)
	host, err := SeedFromRemote(ctx, paths, pin, seedURL)
	if err == nil {
		return host, nil
	}
	log.Warnf("%s: nothing is serving the session's git yet (%v) — waiting up to %s for a member to take it over",
		pin, err, BoxSeedWait)
	return waitForAGitHolderThenSeed(ctx, client, pin, self, paths, freshest, err, log)
}

func waitForAGitHolderThenSeed(ctx context.Context, client *controlplane.Client, pin, self string, paths session.Paths, freshest string, lastErr error, log *logx.Logger) (*canonical.Host, error) {
	wctx, cancel := context.WithTimeout(ctx, BoxSeedWait)
	defer cancel()
	said := ""
	for {
		select {
		case <-wctx.Done():
			return nil, fmt.Errorf("no copy of main on disk for %s and nobody served the session's git within %s "+
				"(%s holds the freshest replica) — refusing to publish an empty main over it. Last attempt: %w",
				pin, BoxSeedWait, freshest, lastErr)
		case <-time.After(controlplane.MemberCycle):
		}
		sess, err := client.Session(wctx, pin)
		if err != nil {
			lastErr = err
			continue
		}
		holder, ok := sess.Leases[controlplane.ServiceGit]
		if !ok || holder.Owner == "" || holder.Owner == self || !holder.Live(time.Now()) {
			if said != "nobody" {
				said = "nobody"
				log.Infof("%s: still nobody holds the session's git — %s has the freshest replica", pin, freshest)
			}
			continue
		}
		seedURL, err := client.EndpointURL(wctx, pin, controlplane.EndpointGit)
		if err != nil {
			lastErr = err
			continue
		}
		who := holder.OwnerName
		if who == "" {
			who = holder.Owner
		}
		if said != who {
			said = who
			log.Infof("%s: %s holds the session's git now — seeding from %s", pin, who, seedURL)
		}
		host, err := SeedFromRemote(wctx, paths, pin, seedURL)
		if err == nil {
			log.Infof("%s: seeded from %s", pin, who)
			return host, nil
		}
		lastErr = err
		log.Debugf("%s: %s holds git but is not serving it yet (%v) — retrying", pin, who, err)
	}
}

func RequireHistory(ctx context.Context, host *canonical.Host) error {
	c := &sbGit.Cmd{Dir: host.Bare}
	if _, err := c.Output(ctx, "rev-parse", "--verify", "main"); err != nil {
		return fmt.Errorf("%s has no history on main — refusing to serve it: %w", host.Bare, err)
	}
	return nil
}

func SeedFromRemote(ctx context.Context, paths session.Paths, pin, url string) (*canonical.Host, error) {
	if paths.Main == "" || paths.Checkout == "" {
		return nil, fmt.Errorf("no session folder to seed main into")
	}
	bare, err := filepath.Abs(paths.Main)
	if err != nil {
		return nil, err
	}
	work, err := filepath.Abs(paths.Checkout)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(work), 0o755); err != nil {
		return nil, err
	}
	if err := durability.SeedFrom(ctx, url, bare); err != nil {
		if rmErr := os.RemoveAll(bare); rmErr != nil {
			return nil, fmt.Errorf("seed from url: %w (and the partial clone at %s could not be removed: %v)", err, bare, rmErr)
		}
		return nil, fmt.Errorf("seed from url: %w", err)
	}
	_ = sbGit.Run(ctx, bare, "config", "http.receivepack", "true")
	_ = os.RemoveAll(work)
	if err := sbGit.Run(ctx, "", "clone", "--branch", "main", bare, work); err != nil {
		_ = os.RemoveAll(work)
		if err := sbGit.Run(ctx, "", "clone", bare, work); err != nil {
			return nil, err
		}
		c := &sbGit.Cmd{Dir: work}
		if err := c.Run(ctx, "branch", "-M", "main"); err != nil {
			logx.New("serve").Warnf("naming the seeded branch main in %s: %v", work, err)
		}
		if err := c.Run(ctx, "push", "origin", "main"); err != nil {
			logx.New("serve").Warnf("publishing the seeded main to %s: %v", bare, err)
		}
	}
	return &canonical.Host{
		Root: filepath.Dir(bare), PIN: pin, Bare: bare, Work: work,
		Srv: &gitserver.Server{Bare: bare},
	}, nil
}

func splitURL(raw string) (host string, port int) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", 0
	}
	h := u.Hostname()
	p := u.Port()
	if p == "" {
		return h, 0
	}
	n, _ := strconv.Atoi(p)
	return h, n
}

func sessionNetFor(ctx context.Context, sess controlplane.Session, bind string, ticket func() (string, error)) (*gitserver.SessionNet, error) {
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
	return &gitserver.SessionNet{
		Relay: sess.RelayAddr, PIN: sess.PIN, Key: key, Context: context.WithoutCancel(ctx),
		Direct: DirectIsPublishable(bind),
		Ticket: ticket,
	}, nil
}

func WaitForIncumbentToStandDown(ctx context.Context, log *logx.Logger, service string, start func() (string, error), bound time.Duration) (string, error) {
	deadline := time.Now().Add(bound)
	if d, ok := ctx.Deadline(); ok && d.Add(-standDownMargin).Before(deadline) {
		deadline = d.Add(-standDownMargin)
		bound = time.Until(deadline).Round(time.Second)
	}
	log.Infof("the previous %s holder is still registered — waiting for it to stand down (up to %s)", service, bound)
	for {
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("stopped waiting for the previous %s holder to stand down: %w", service, ctx.Err())
		case <-time.After(standDownPoll):
		}
		url, err := start()
		if err == nil {
			log.Infof("the previous %s holder stood down — serving", service)
			return url, nil
		}
		if !errors.Is(err, sessionnet.ErrHolderBusy) {
			return "", err
		}
		if time.Now().After(deadline) {
			log.Warnf("the previous %s holder is still registered after %s — giving up", service, bound)
			return "", fmt.Errorf("the previous %s holder did not stand down within %s: %w", service, bound, err)
		}
	}
}

const (
	standDownPoll   = 500 * time.Millisecond
	standDownMargin = 5 * time.Second
)

func DirectIsPublishable(bind string) bool {
	if netbind.DirectSuppressed() {
		return false
	}
	host, err := netbind.AdvertiseHostMode(bind)
	if err != nil || host == "" {
		return false
	}
	return !netbind.LoopbackURL("http://" + host)
}

func LogsURLFromGit(gitURL string) string {
	if sessionnet.IsSessionURL(gitURL) {
		pin, service, _, err := sessionnet.ParseURL(gitURL)
		if err != nil {
			return ""
		}
		return sessionnet.FormatURL(pin, service, "logs")
	}
	u, err := url.Parse(gitURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.Scheme + "://" + u.Host + "/logs"
}

func servesDevFrom(ctx context.Context, paths session.Paths, opt Options) bool {
	if len(opt.DevCommand) > 0 {
		return true
	}
	if !session.IsBareRepo(paths.Main) {
		return false
	}
	return len(runfile.ReadFromMain(ctx, &canonical.Host{Bare: paths.Main, Work: paths.Checkout}).Dev) > 0
}

func standupRole(opt Options) session.Role {
	if opt.ServeOnly {
		return session.RoleBox
	}
	return session.RoleClient
}

func defaultMemberName(opt Options) string {
	if opt.Name != "" {
		return opt.Name
	}
	if opt.ServeOnly {
		return "box"
	}
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	return "member"
}

func ProjectRuntime(starterID string, dev []string, dir string) string {
	if s, ok := starter.Lookup(starterID); ok && s.Lang != "static" {
		return s.Lang
	}
	if dir != "" {
		dev = runfile.Resolve(dev, runfile.Read(dir).Dev, func() []string { return devserver.DetectDev(dir) })
	}
	return devserver.CommandRuntime(dev)
}

func ProjectStack(runtime string) *controlplane.StackInfo {
	if runtime == "" {
		return nil
	}
	out := &controlplane.StackInfo{Runtime: runtime}
	for _, s := range detect.Probe().Stacks {
		if s.Runtime == runtime {
			out.Version, out.PkgMgr = s.Version, s.PkgMgr
			break
		}
	}
	return out
}
