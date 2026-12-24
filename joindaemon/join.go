package joindaemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwylynko/clubhouse-cli/admission"
	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/contracts"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/detect"
	"github.com/nwylynko/clubhouse-cli/devserver"
	"github.com/nwylynko/clubhouse-cli/durability"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/netbind"
	"github.com/nwylynko/clubhouse-cli/placement"
	"github.com/nwylynko/clubhouse-cli/runtime"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/sessionnet"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

type Options struct {
	PIN     string
	Name    string
	Control *controlplane.Client

	ConductsHere bool
}

type Joined struct {
	Session  session.Session
	Paths    session.Paths
	Remote   string
	MemberID string
	Name     string
	Control  *controlplane.Client
	stop     chan struct{}
	log      *logx.Logger

	stopOnce  sync.Once
	loops     sync.WaitGroup
	leaveOnce sync.Once

	Placement *placement.Loop
	Outbox    *controlplane.Outbox

	conductsElsewhereInThisProcess bool

	incumbentBound time.Duration

	mirrorMu sync.Mutex

	mu          sync.Mutex
	served      *canonical.Host
	mechanical  *conductor.Merger
	durable     *durability.Mirror
	devLogs     *devserver.LogBuffer
	dev         *devserver.Supervisor
	devInstall  []string
	devHolder   *devserver.Holder
	devRuntime  *runtime.Reconciler
	fleet       *conductor.Fleet
	fleetHost   *canonical.Host
	publisher   *conductor.StatePublisher
	refreshGate *conductor.RefreshGate
	fleetLogs   *conductor.RemoteLogSource
	devURL      string

	upgradeRefusal string
}

func (j *Joined) Done() <-chan struct{} { return j.stop }

func (j *Joined) UpgradeRequired() bool { return j.UpgradeRequiredReason() != "" }

func (j *Joined) UpgradeRequiredReason() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.upgradeRefusal
}

func (j *Joined) noteUpgradeRequired(sentence string) {
	j.mu.Lock()
	first := j.upgradeRefusal == ""
	j.upgradeRefusal = sentence
	j.mu.Unlock()
	if first {
		j.log.Warnf("%s — this machine's git sync keeps working over the relay until its last session ticket expires (up to an hour), so finish what you are pushing", sentence)
	}
}

func (j *Joined) clearUpgradeRequired() {
	j.mu.Lock()
	had := j.upgradeRefusal != ""
	j.upgradeRefusal = ""
	j.mu.Unlock()
	if had {
		j.log.Infof("the control plane accepts this build again — the version refusal is over")
	}
}

func hostnameOr(def string) string {
	if h, err := os.Hostname(); err == nil && h != "" {
		return h
	}
	return def
}

func Join(ctx context.Context, opt Options) (*Joined, error) {
	if err := controlplane.ValidatePIN(opt.PIN); err != nil {
		return nil, err
	}
	if err := noDaemonRunningHere(opt.PIN); err != nil {
		return nil, err
	}
	name := opt.Name
	if name == "" {
		name = session.DefaultMemberName()
	}
	log := logx.New("join")
	root := session.ForPin(opt.PIN).Root
	_, statErr := os.Stat(root)
	firstJoin := os.IsNotExist(statErr)
	var joinErr error
	defer func() {
		if joinErr == nil || !firstJoin {
			return
		}
		_ = os.RemoveAll(root)
		if errors.Is(joinErr, controlplane.ErrDeclined) {
			if err := session.RecordDeclined(opt.PIN, joinErr.Error()); err != nil {
				log.Warnf("could not record that %s declined this join: %v", opt.PIN, err)
			}
		}
	}()
	standup, err := session.BeginStandup(opt.PIN, session.RoleClient, "client/"+name)
	if err != nil {
		return nil, err
	}
	defer standup.Release()
	client := opt.Control
	if client == nil {
		client = controlplane.NewClient(controlplane.BaseURL(""))
	}
	hostname, _ := os.Hostname()
	sess, memberID, err := resolveJoinSession(ctx, client, opt.PIN, name, hostname, log)
	if errors.Is(err, controlplane.ErrDeclined) && !firstJoin {
		if rerr := session.RecordDeclined(opt.PIN, err.Error()); rerr != nil {
			log.Warnf("could not record that %s declined this join: %v", opt.PIN, rerr)
		}
	}
	if err != nil {
		joinErr = err
		return nil, err
	}
	gitURL := ""
	// raw endpoint ok: read for the log line below and for unreachableHint, which
	if ep, ok := sess.Endpoints[controlplane.EndpointGit]; ok {
		gitURL = ep.URL
	}
	published := gitURL
	paths := session.ForPin(opt.PIN)
	if moved, err := session.MigrateLayout(opt.PIN); err != nil {
		return nil, err
	} else if moved {
		log.Infof("moved this machine's copy of %s's main branch to %s", opt.PIN, paths.Main)
	}
	joined, jerr := alreadyJoinedHere(opt.PIN, paths)
	if jerr != nil {
		return nil, jerr
	}
	gitLease := sess.Leases[controlplane.ServiceGit]
	me := memberID
	if me == "" {
		me = session.ReadMemberID(opt.PIN)
	}
	nobodyServes := !gitLease.Live(time.Now()) || (me != "" && gitLease.Owner == me)
	nobodyHint := ""
	if nobodyServes && !joined {
		nobodyHint = fmt.Sprintf("\nnobody is serving session %s right now, and this machine has no copy of its code — "+
			"a member who was in it can bring it back with `club join %s`, then join again", opt.PIN, opt.PIN)
	}
	if gitURL == "" && nobodyHint != "" {
		return nil, errors.New(strings.TrimPrefix(nobodyHint, "\n"))
	}
	if gitURL == "" && !(nobodyServes && joined) {
		return nil, fmt.Errorf("session %s has no git endpoint yet (nobody has started serving it)", opt.PIN)
	}
	log.Infof("control plane ok — %s resolved: git=%s generation=%d served from=%s", opt.PIN, orUnknown(gitURL), sess.Generation, orUnknown(sess.HostMachine))
	if gitURL != "" {
		dialable, err := client.Dialable(ctx, sess, gitURL)
		if err != nil {
			return nil, fmt.Errorf("reach %s for session %s: %w", gitURL, opt.PIN, err)
		}
		gitURL = dialable
	}
	if hint := unreachableHint(published, client.Base); hint != "" {
		log.Warnf("%s", hint)
	}
	if err := os.MkdirAll(paths.Root, 0o755); err != nil {
		return nil, err
	}
	branch := "client/" + name
	id := sbGit.SessionIdentity(name, opt.PIN)
	if joined && nobodyServes {
		log.Infof("nobody is serving %s's git right now — resuming %s; this machine can serve it from %s", opt.PIN, paths.Work, paths.Main)
	} else if joined {
		log.Infof("resuming the existing work tree at %s (branch %s)", paths.Work, branch)
		if err := syncengine.Repoint(ctx, paths.Work, paths.Main, gitURL, id); err != nil {
			return nil, fmt.Errorf("follow %s to its current git endpoint: %w%s", opt.PIN, err, diagnose(published))
		}
	} else {
		log.Infof("cloning work tree on branch %s from %s", branch, gitURL)
		if err := syncengine.CloneClient(ctx, gitURL, paths.Work, branch, id); err != nil {
			return nil, fmt.Errorf("clone work: %w%s%s", err, diagnose(published), nobodyHint)
		}
		log.Debugf("copying main from %s", gitURL)
		if err := sbGit.Run(ctx, "", "clone", "--bare", gitURL, paths.Main); err != nil {
			return nil, fmt.Errorf("copy main: %w%s%s", err, diagnose(published), nobodyHint)
		}
	}
	if err := contracts.Install(paths.Work, opt.PIN); err != nil {
		return nil, fmt.Errorf("install contracts: %w", err)
	}
	meta := session.Session{
		PIN:             opt.PIN,
		Role:            session.RoleClient,
		Branch:          branch,
		HostOverlayAddr: sess.OverlayAddr,
		Capability:      detect.Probe(),
	}
	if err := meta.Save(); err != nil {
		return nil, err
	}
	if err := standup.Ready(meta, paths.Work); err != nil {
		log.Warnf("could not mark %s ready: %v", opt.PIN, err)
	}
	_ = syncengine.SaveCursors(paths.Cursors, syncengine.Cursors{
		Endpoint: gitURL, Generation: sess.Generation,
	})
	// Not cancelled with ctx: a request cut off here can still reach the server,
	// after the leave that follows, and put this member back in.
	if mid, err := client.JoinMember(context.WithoutCancel(ctx), opt.PIN, controlplane.MemberJoinRequest{
		Name: name, Role: controlplane.RoleClient, Branch: branch, Machine: hostname,
		Harness: localHarness(), Capability: controlplane.CapFromProfile(detect.Probe()),
	}); errors.Is(err, controlplane.ErrUpgradeRequired) {
		joinErr = controlplane.ErrUpgradeRequired
		return nil, joinErr
	} else if err != nil {
		log.Warnf("member join: %v", err)
	} else if mid != "" {
		memberID = mid
	}
	if memberID != "" {
		meta.MemberID = memberID
		_ = meta.Save()
	}
	j := &Joined{
		Session: meta, Paths: paths, Remote: gitURL, MemberID: memberID, Name: name,
		Control: client, stop: make(chan struct{}), log: log, devLogs: &devserver.LogBuffer{},
	}
	j.conductsElsewhereInThisProcess = opt.ConductsHere
	j.Placement = j.newPlacementLoop()
	if opt.ConductsHere {
		if err := j.Placement.Adopt(ctx, controlplane.ServiceConductor); err != nil {
			log.Warnf("could not record that this process conducts %s (%v) — another member may take the conductor", opt.PIN, err)
		}
	}
	j.Control.Watch(context.Background(), j.Session.PIN)
	if j.MemberID != "" {
		j.Outbox = controlplane.NewOutbox(j.Control, j.Session.PIN, j.MemberID)
		j.Control.RegisterOutbox(j.Session.PIN, j.Outbox)
		if j.Placement != nil {
			j.Placement.Outbox = j.Outbox
		}
	}
	j.startLoops()
	log.Infof("member daemon running for %s (branch %s)", opt.PIN, branch)
	return j, nil
}

func (j *Joined) startLoops() {
	j.loops.Add(2)
	go func() {
		ended := j.mirrorLoop()
		j.loops.Done()
		if ended {
			j.Close()
		}
	}()
	go func() {
		defer j.loops.Done()
		j.fleetLoop()
	}()
}

func (j *Joined) mirrorLoop() (sessionEnded bool) {
	t := time.NewTicker(controlplane.MemberCycle)
	defer t.Stop()
	var lastMain string
	id := sbGit.SessionIdentity(strings.TrimPrefix(j.Session.Branch, "client/"), j.Session.PIN)
	admissionLog := &admission.Log{Control: j.Control, PIN: j.Session.PIN}
	updates := j.Control.Updates(j.Session.PIN)
	mirrorFloor := time.NewTimer(controlplane.Floor(controlplane.MirrorFloor, j.Control.StreamLive(j.Session.PIN)))
	defer mirrorFloor.Stop()
	fetchNow, refreshFailed := true, false
	for {
		select {
		case <-j.stop:
			return false
		case u, ok := <-updates:
			if !ok {
				updates = nil
				continue
			}
			for _, e := range u.Events {
				switch e.Kind {
				case "main.advanced", "host.cutover", controlplane.EventSyncPushed, controlplane.EventMergeApplied:
					fetchNow = true
				}
				if e.Kind == controlplane.EventSessionEnded {
					j.log.Warnf("%s ended session %s", payloadName(e), j.Session.PIN)
				}
				j.standDownIfMoved(e)
				if r, ok := controlplane.MergeRefusalOf(e); ok &&
					(r.Branch == j.Session.Branch || r.Reason == controlplane.RefusedMarkersOnMain) {
					j.log.Warnf("%s", r.Line())
				}
				if e.Kind == "host.cutover" && !j.ServesGit() {
					ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
					j.log.Infof("the session's git moved — following it")
					j.followHost(ctx, j.Paths.Main, id)
					cancel()
				}
			}
			admissionLog.Stream(u.Events)
		case <-mirrorFloor.C:
			fetchNow = true
			mirrorFloor.Reset(controlplane.Floor(controlplane.MirrorFloor, j.Control.StreamLive(j.Session.PIN)))
		case <-t.C:
			if !j.Control.StreamLive(j.Session.PIN) {
				admissionLog.Poll(context.Background())
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			serving := j.ServesGit()
			j.followHost(ctx, j.mainToRepoint(), id)
			if fetchNow && serving {
				fetchNow = false
			}
			if fetchNow && j.mirrorMu.TryLock() {
				retrying := refreshFailed
				fetchNow, refreshFailed = false, false
				if !j.ServesGit() {
					url, _, err := j.Control.GitURL(ctx, j.Session.PIN)
					if err == nil {
						err = syncengine.RefreshMirrorFrom(ctx, j.Paths.Main, url)
					}
					if err != nil && !j.stopping() {
						fetchNow, refreshFailed = true, true
						switch {
						case retrying:
							j.log.Debugf("refresh main, still trying: %v", err)
						case url == "":
							j.log.Debugf("refresh main (nobody serves git yet): %v", err)
						default:
							j.log.Warnf("refresh main: %v", err)
						}
					}
				}
				j.mirrorMu.Unlock()
				if !mirrorFloor.Stop() {
					select {
					case <-mirrorFloor.C:
					default:
					}
				}
				mirrorFloor.Reset(controlplane.Floor(controlplane.MirrorFloor, j.Control.StreamLive(j.Session.PIN)))
			}
			main, _ := sbGit.Output(ctx, j.Paths.Main, "rev-parse", "refs/heads/main")
			main = strings.TrimSpace(main)
			if main != lastMain && lastMain != "" && j.Placement != nil {
				j.Placement.Retry(controlplane.ServiceDev)
			}
			if main != lastMain && serving {
				j.mirrorMain(ctx)
			}
			j.followMainInDevCheckout(ctx)
			if j.Outbox != nil {
				j.Outbox.SetMember(controlplane.MemberUpdate{
					MainMirrorSHA: main, MainMirrorHeight: mirrorHeight(ctx, j.Paths.Main),
					Branch: j.Session.Branch, Harness: localHarness(),
					Capability: controlplane.CapFromProfile(detect.Probe()),
				})
				if j.Placement != nil {
					for _, svc := range controlplane.Services {
						if j.Placement.HoldsService(svc) {
							j.Outbox.Hold(svc)
						}
					}
				}
				res, err := j.Outbox.Flush(ctx)
				if errors.Is(err, controlplane.ErrNoSession) || errors.Is(err, controlplane.ErrUnauthorized) {
					j.log.Warnf("session %s ended — stopping join daemon (%v)", j.Session.PIN, err)
					cancel()
					return true
				}
				if errors.Is(err, controlplane.ErrUpgradeRequired) {
					j.noteUpgradeRequired(err.Error())
				} else if err != nil {
					j.log.Debugf("member cycle: %v", err)
				} else {
					j.clearUpgradeRequired()
					if j.Placement != nil {
						j.Placement.ApplyLost(ctx, res.Lost)
					}
				}
			} else if j.MemberID != "" {
				err := j.Control.Heartbeat(ctx, j.Session.PIN, j.MemberID, controlplane.MemberUpdate{
					MainMirrorSHA: main, MainMirrorHeight: mirrorHeight(ctx, j.Paths.Main),
					Branch: j.Session.Branch, Harness: localHarness(),
					Capability: controlplane.CapFromProfile(detect.Probe()),
				})
				if errors.Is(err, controlplane.ErrNoSession) || errors.Is(err, controlplane.ErrUnauthorized) {
					j.log.Warnf("session %s ended — stopping join daemon (%v)", j.Session.PIN, err)
					cancel()
					return true
				}
				if errors.Is(err, controlplane.ErrUpgradeRequired) {
					j.noteUpgradeRequired(err.Error())
				} else if err == nil {
					j.clearUpgradeRequired()
				}
			}
			if j.stopping() {
				cancel()
				return false
			}
			if j.Placement != nil {
				if err := j.Placement.Tick(ctx); err != nil {
					if errors.Is(err, controlplane.ErrNoSession) || errors.Is(err, controlplane.ErrUnauthorized) {
						j.log.Warnf("session %s ended — stopping join daemon (%v)", j.Session.PIN, err)
						cancel()
						return true
					}
					j.log.Debugf("placement: %v", err)
				}
			}
			if j.stopping() {
				cancel()
				return false
			}
			j.keepDevPublished(ctx)
			j.ensureDevForwarder(ctx)
			cancel()
			if main != "" && main != lastMain {
				if lastMain != "" {
					j.log.Infof("main advanced to %s (run `club sync` to integrate)", shortSHA(main))
				} else {
					j.log.Debugf("main at %s", shortSHA(main))
				}
				lastMain = main
			}
		}
	}
}

func (j *Joined) followHost(ctx context.Context, mirror string, id sbGit.Identity) {
	repointed, _ := syncengine.FollowHost(ctx, syncengine.FollowOpts{
		Work: j.Paths.Work, Mirror: mirror, PIN: j.Session.PIN,
		Cursors: j.Paths.Cursors, ID: id,
		Resolve: func(ctx context.Context, pin string) (string, int, error) {
			return j.Control.GitURL(ctx, pin)
		},
	})
	if !repointed || j.ServesGit() || j.Session.Branch == "" || !isRepo(j.Paths.Work) {
		return
	}
	pushed, err := syncengine.OfferBranch(ctx, j.Paths.Work, j.Session.Branch)
	switch {
	case err != nil:
		j.log.Infof("could not give the new git host your synced work yet (the next sync sends it): %v", err)
	case pushed:
		j.log.Debugf("offered %s to the new git host", j.Session.Branch)
	}
}

func (j *Joined) standDownIfMoved(e controlplane.Event) {
	if e.Kind == "host.takeover" || j.handedAway(e) {
		j.standDownWhatWasTaken()
	}
}

func (j *Joined) handedAway(e controlplane.Event) bool {
	if e.Kind != "lease.handover" || j.Placement == nil {
		return false
	}
	service, _ := e.Payload["service"].(string)
	to, _ := e.Payload["memberId"].(string)
	return service != "" && to != j.MemberID && j.Placement.HoldsService(service)
}

func (j *Joined) standDownWhatWasTaken() {
	if j.Outbox == nil || j.Placement == nil {
		return
	}
	held := false
	for _, svc := range controlplane.Services {
		if j.Placement.HoldsService(svc) {
			j.Outbox.Hold(svc)
			held = true
		}
	}
	if !held {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := j.Outbox.Flush(ctx)
	if err != nil {
		j.log.Debugf("stand down after takeover: %v", err)
		return
	}
	j.Placement.ApplyLost(ctx, res.Lost)
}

func (j *Joined) Fleet() *conductor.Fleet {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.fleet
}

func (j *Joined) DevURL() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.devURL
}

func (j *Joined) ensureDevForwarder(ctx context.Context) {
	j.mu.Lock()
	have := j.devURL
	j.mu.Unlock()
	if have != "" {
		return
	}
	url, err := j.Control.EndpointURL(ctx, j.Session.PIN, controlplane.EndpointDev)
	if err != nil || url == "" {
		return
	}
	j.mu.Lock()
	j.devURL = url
	j.mu.Unlock()
	if err := session.PublishDevURL(j.Session.PIN, url); err != nil {
		j.log.Warnf("could not publish the dev URL for `club site`: %v", err)
	}
	if plain := sessionnet.LoopbackURL(url); plain != url {
		j.log.Infof("dev server: %s (scripts: %s)", url, plain)
	} else {
		j.log.Infof("dev server: %s", url)
	}
}

func unreachableHint(gitURL, controlBase string) string {
	if !netbind.LoopbackURL(gitURL) || netbind.LoopbackURL(controlBase) {
		return ""
	}
	return fmt.Sprintf("the member serving git published a loopback endpoint (%s): that address means that member's OWN machine, so it is unreachable from here. The session needs a non-loopback control plane (so the member serving git publishes a routable direct address) or a session relay.", gitURL)
}

func diagnose(gitURL string) string {
	if !netbind.LoopbackURL(gitURL) {
		return ""
	}
	return fmt.Sprintf("\nhint: %s is a loopback address — reachable only from the machine that published it. "+
		"Either the club process serving git on THIS machine is not running, or the member serving git is on another machine and the session needs a non-loopback control plane (or a session relay) so it advertises a routable address.", gitURL)
}

func orUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func resolveJoinSession(ctx context.Context, client *controlplane.Client, pin, name, machine string, log *logx.Logger) (controlplane.Session, string, error) {
	if session.ReadMemberSecret(pin) != "" {
		sess, err := client.Session(ctx, pin)
		switch {
		case err == nil:
			return sess, "", nil
		case errors.Is(err, controlplane.ErrUpgradeRequired):
			return controlplane.Session{}, "", controlplane.ErrUpgradeRequired
		case errors.Is(err, controlplane.ErrUnauthorized) || errors.Is(err, controlplane.ErrNoSession):
			log.Debugf("the saved membership of %s is not accepted (%v) — knocking as a new member", pin, err)
			if cerr := session.ClearMembership(pin); cerr != nil {
				return controlplane.Session{}, "", fmt.Errorf("forget the old membership of %s: %w", pin, cerr)
			}
			client.ForgetMembership(pin)
		default:
			return controlplane.Session{}, "", fmt.Errorf("resolve pin %s via control plane %s: %w", pin, client.Base, err)
		}
	}
	reqID, err := knockID(pin)
	if err != nil {
		return controlplane.Session{}, "", err
	}
	log.Debugf("knocking on %s as %s@%s", pin, name, machine)
	var withdrawToken string
	onPending := func(p controlplane.RedeemPending) {
		if p.WithdrawToken != "" {
			withdrawToken = p.WithdrawToken
		}
		log.Infof("%s", admission.WaitLine(pin, p.Acceptors))
	}
	res, err := client.Redeem(ctx, pin, controlplane.RedeemRequest{
		Name: name, Machine: machine, RequestID: reqID,
	}, onPending)
	if errors.Is(err, controlplane.ErrKnockSpent) {
		log.Warnf("the earlier join request for %s was accepted while this machine was disconnected, "+
			"and its secret was not delivered — knocking again, which needs one more accept", pin)
		if err := session.ClearRequestID(pin); err != nil {
			return controlplane.Session{}, "", err
		}
		if reqID, err = knockID(pin); err != nil {
			return controlplane.Session{}, "", err
		}
		withdrawToken = ""
		res, err = client.Redeem(ctx, pin, controlplane.RedeemRequest{
			Name: name, Machine: machine, RequestID: reqID,
		}, onPending)
	}
	if err != nil && ctx.Err() != nil {
		if withdrawToken != "" {
			withdrawKnock(client, pin, reqID, withdrawToken, log)
		}
		return controlplane.Session{}, "", &stoppedWaiting{pin: pin, err: ctx.Err()}
	}
	if err != nil {
		if errors.Is(err, controlplane.ErrUpgradeRequired) {
			return controlplane.Session{}, "", controlplane.ErrUpgradeRequired
		}
		if errors.Is(err, controlplane.ErrDeclined) {
			return controlplane.Session{}, "", fmt.Errorf("%w — ask someone in the session, or try again", err)
		}
		if errors.Is(err, controlplane.ErrDoorClosed) || errors.Is(err, controlplane.ErrDoorFull) {
			return controlplane.Session{}, "", err
		}
		if errors.Is(err, controlplane.ErrNoSession) {
			if localSessionState(pin) {
				return controlplane.Session{}, "", errors.New(endedText(pin))
			}
			return controlplane.Session{}, "", err
		}
		return controlplane.Session{}, "", fmt.Errorf("resolve pin %s via control plane %s: %w", pin, client.Base, err)
	}
	return res.Session, res.MemberID, nil
}

const withdrawTimeout = 2 * time.Second

type stoppedWaiting struct {
	pin string
	err error
}

func (e *stoppedWaiting) Error() string { return "stopped waiting to be let into " + e.pin }
func (e *stoppedWaiting) Unwrap() error { return e.err }

func withdrawKnock(client *controlplane.Client, pin, reqID, token string, log *logx.Logger) {
	ctx, cancel := context.WithTimeout(context.Background(), withdrawTimeout)
	defer cancel()
	if err := client.WithdrawKnock(ctx, pin, reqID, token); err != nil {
		log.Warnf("could not withdraw the join request for %s (%v) — it lapses on its own within %v",
			pin, err, controlplane.StreamSilentAfter)
	} else {
		log.Infof("withdrew the join request for %s", pin)
	}
	if err := session.ClearRequestID(pin); err != nil {
		log.Warnf("could not forget the join request id for %s: %v", pin, err)
	}
}

func knockID(pin string) (string, error) {
	if id := session.ReadRequestID(pin); id != "" {
		return id, nil
	}
	id, err := session.NewRequestID()
	if err != nil {
		return "", err
	}
	if err := session.WriteRequestID(pin, id); err != nil {
		return "", err
	}
	return id, nil
}

func localSessionState(pin string) bool {
	if session.ReadMemberSecret(pin) != "" {
		return true
	}
	p := session.ForPin(pin)
	if _, err := os.Stat(p.Meta); err == nil {
		return true
	}
	return isRepo(p.Work) || isRepo(p.Main) || session.HasLegacyLayout(pin)
}

func alreadyJoinedHere(pin string, paths session.Paths) (bool, error) {
	work, main := isRepo(paths.Work), isRepo(paths.Main)
	switch {
	case work && main:
		return true, nil
	case !work && !main:
		if entries, err := os.ReadDir(paths.Work); err == nil && len(entries) > 0 {
			return false, fmt.Errorf("%s already exists and is not a club work tree — move it aside, then join again", paths.Work)
		}
		return false, nil
	default:
		have, missing := paths.Work, paths.Main
		if !work {
			have, missing = paths.Main, paths.Work
		}
		return false, fmt.Errorf("session %s is half-present on this machine: %s is a git repo but %s is not. "+
			"Nothing here is safe to guess at — copy anything you need out of %s, remove %s, then join again",
			pin, have, missing, paths.Work, paths.Root)
	}
}

func isRepo(dir string) bool {
	if dir == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		return true
	}
	if _, err := os.Stat(filepath.Join(dir, "HEAD")); err == nil {
		if _, err := os.Stat(filepath.Join(dir, "objects")); err == nil {
			return true
		}
	}
	return false
}

func noDaemonRunningHere(pin string) error {
	m, ok := session.LiveHere(pin)
	if !ok || m.PID == os.Getpid() {
		return nil
	}
	return fmt.Errorf("a club daemon is already running here for %s (pid %d, started %s) — "+
		"use `club open %s` for a shell in the work tree, or stop that process first",
		pin, m.PID, m.StartedAt.Local().Format("15:04:05"), pin)
}

func payloadName(e controlplane.Event) string {
	if n, _ := e.Payload["name"].(string); n != "" {
		return n
	}
	return "a member"
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func (j *Joined) Close() {
	j.stopOnce.Do(func() {
		select {
		case <-j.stop:
		default:
			close(j.stop)
		}
	})
	j.loops.Wait()
	j.leaveOnce.Do(j.leave)
}

func (j *Joined) leave() {
	if j.Control != nil {
		j.Control.CloseWatch(j.Session.PIN)
		j.Control.UnregisterOutbox(j.Session.PIN)
	}
	if j.Placement != nil {
		j.Placement.ReleaseAll(context.Background())
	}
	if j.MemberID != "" && j.Control != nil {
		if err := j.Control.Leave(context.Background(), j.Session.PIN, j.MemberID); err != nil {
			j.log.Warnf("could not tell session %s that you left, so the others may still see you in it: %v", j.Session.PIN, err)
		}
	}
	for _, svc := range controlplane.Services {
		_ = j.stopService(context.Background(), svc)
	}
	_ = session.ClearLive(j.Session.PIN)
}

func mirrorHeight(ctx context.Context, mirror string) int {
	out, err := sbGit.Output(ctx, mirror, "rev-list", "--count", "refs/heads/main")
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil {
		return 0
	}
	return n
}

func localHarness() string { return usable.get() }

func UsableHarness(ctx context.Context) string {
	if c := harness.FirstUsable(ctx); c != nil {
		return string(c.Name)
	}
	return ""
}

const usableRecheck = time.Minute

type usableCache struct {
	mu         sync.Mutex
	name       string
	at         time.Time
	refreshing bool
}

var usable = &usableCache{}

func (c *usableCache) get() string {
	c.mu.Lock()
	if c.at.IsZero() {
		c.mu.Unlock()
		name := UsableHarness(context.Background())
		c.mu.Lock()
		c.name, c.at = name, time.Now()
		c.mu.Unlock()
		return name
	}
	if time.Since(c.at) > usableRecheck && !c.refreshing {
		c.refreshing = true
		go func() {
			name := UsableHarness(context.Background())
			c.mu.Lock()
			c.name, c.at, c.refreshing = name, time.Now(), false
			c.mu.Unlock()
		}()
	}
	name := c.name
	c.mu.Unlock()
	return name
}
