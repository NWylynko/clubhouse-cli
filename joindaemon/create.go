package joindaemon

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/nwylynko/clubhouse-cli/canonical"
	"github.com/nwylynko/clubhouse-cli/conductor"
	"github.com/nwylynko/clubhouse-cli/contracts"
	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/detect"
	"github.com/nwylynko/clubhouse-cli/durability"
	sbGit "github.com/nwylynko/clubhouse-cli/git"
	"github.com/nwylynko/clubhouse-cli/hoststart"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/runfile"
	"github.com/nwylynko/clubhouse-cli/session"
	"github.com/nwylynko/clubhouse-cli/starter"
	"github.com/nwylynko/clubhouse-cli/syncengine"
)

type CreateOptions struct {
	PIN            string
	Name           string
	SeedDir        string
	SeedURL        string
	SeedRepo       string
	SeedBranch     string
	Brief          string
	Starter        string
	Conductor      string
	Model          string
	Agents         map[string]controlplane.RoleAgent
	DevCommand     []string
	InstallCommand []string
	MirrorURL      string
	Control        *controlplane.Client
}

type Created struct {
	PIN      string
	MemberID string
	Paths    session.Paths
	Fresh    bool
}

func Create(ctx context.Context, opt CreateOptions) (*Created, error) {
	if opt.PIN != "" {
		if err := controlplane.ValidatePIN(opt.PIN); err != nil {
			return nil, err
		}
	}
	mirrorURL, err := durability.NormalizeRemoteURL(opt.MirrorURL)
	if err != nil {
		return nil, err
	}
	if opt.SeedDir != "" {
		if err := canonical.PreflightSeedDir(opt.SeedDir); err != nil {
			return nil, err
		}
	}
	if opt.SeedRepo != "" && (opt.SeedDir != "" || opt.SeedURL != "") {
		return nil, fmt.Errorf("a session starts from one place: a repo's history (%s), a folder or a URL — not more than one", opt.SeedRepo)
	}
	name := opt.Name
	if name == "" {
		name = session.DefaultMemberName()
	}
	client := opt.Control
	if client == nil {
		client = controlplane.NewClient(controlplane.BaseURL(""))
	}
	log := logx.New("start")

	if _, herr := client.Wake(ctx); errors.Is(herr, controlplane.ErrUpgradeRequired) {
		return nil, herr
	} else if herr != nil {
		return nil, fmt.Errorf("control plane %s unreachable: %w", client.Base, herr)
	}

	hostname, _ := os.Hostname()
	projectDir := opt.SeedDir
	if projectDir == "" {
		projectDir = opt.SeedRepo
	}
	claim, err := client.Claim(ctx, controlplane.ClaimRequest{
		PIN: opt.PIN, HostMachine: hostname,
		Stack:   hoststart.ProjectStack(hoststart.ProjectRuntime(opt.Starter, opt.DevCommand, projectDir)),
		Harness: opt.Conductor, SeedURL: opt.SeedURL,
		MemberName: name, MemberRole: controlplane.RoleClient,
		Starter:    starter.KnownID(opt.Starter),
		Capability: controlplane.CapFromProfile(detect.Probe()),
	})
	if err != nil {
		return nil, fmt.Errorf("create the session: %w", err)
	}
	pin := claim.Session.PIN
	if err := controlplane.ValidatePIN(pin); err != nil {
		return nil, fmt.Errorf("control plane returned an invalid pin %q: %w", pin, err)
	}
	out := &Created{PIN: pin, MemberID: claim.MemberID, Paths: session.ForPin(pin), Fresh: claim.Created}
	if !claim.Created {
		return out, nil
	}
	log.Infof("session minted as %s", pin)
	paths := out.Paths
	for _, dir := range []string{paths.Main, paths.Work} {
		if _, err := os.Stat(dir); err == nil {
			return nil, fmt.Errorf("%s already exists on this machine — move it aside, then start again", dir)
		}
	}
	if err := os.MkdirAll(paths.Root, 0o755); err != nil {
		return nil, err
	}
	if err := firstCommit(ctx, client, claim, paths, name, opt, mirrorURL, log); err != nil {
		_ = os.RemoveAll(paths.Root)
		_ = client.EndSession(context.WithoutCancel(ctx), pin)
		return nil, err
	}
	return out, nil
}

func firstCommit(ctx context.Context, client *controlplane.Client, claim controlplane.ClaimResponse, paths session.Paths,
	name string, opt CreateOptions, mirrorURL string, log *logx.Logger) error {
	pin := claim.Session.PIN
	id := sbGit.SessionIdentity("club", pin)
	var host *canonical.Host
	var err error
	switch {
	case opt.SeedURL != "":
		log.Infof("seeding main for %s from %s", pin, opt.SeedURL)
		host, err = hoststart.SeedFromRemote(ctx, paths, pin, opt.SeedURL)
	case opt.SeedRepo != "":
		log.Infof("seeding main for %s from %s's history on %s", pin, opt.SeedRepo, opt.SeedBranch)
		host, err = canonical.CreateFromRepo(ctx, paths.Main, paths.Checkout, pin, opt.SeedRepo, opt.SeedBranch)
	default:
		host, err = canonical.CreateAt(ctx, paths.Main, paths.Checkout, pin)
	}
	if err != nil {
		return err
	}
	if opt.SeedDir != "" {
		if err := hoststart.SeedFromDir(ctx, host, opt.SeedDir); err != nil {
			return err
		}
	}
	if err := hoststart.RequireHistory(ctx, host); err != nil {
		return err
	}
	_ = sbGit.Run(ctx, host.Bare, "config", "http.receivepack", "true")
	if opt.Brief != "" {
		if err := conductor.WriteBrief(ctx, host, id, opt.Brief); err != nil {
			log.Warnf("could not record the brief on main (the setup role has nothing to act on): %v", err)
		}
	}
	if err := conductor.WriteContracts(ctx, host, id); err != nil {
		log.Warnf("could not record the agent contracts on main (members still get them locally): %v", err)
	}
	if len(opt.DevCommand) > 0 || len(opt.InstallCommand) > 0 {
		if err := runfile.Commit(ctx, host, id, opt.InstallCommand, opt.DevCommand); err != nil {
			log.Warnf("could not record %s (whoever runs the dev server will detect it instead): %v", runfile.Path, err)
		}
	}
	hoststart.PublishAgents(ctx, client, pin, hoststart.Options{Conductor: opt.Conductor, Model: opt.Model, Agents: opt.Agents})
	if mirrorURL != "" {
		if err := client.PutEndpoint(ctx, pin, controlplane.EndpointMirror, controlplane.EndpointPut{
			URL: mirrorURL, Generation: claim.Session.Generation, Source: durability.SourceRequested,
		}); err != nil {
			return fmt.Errorf("the session mirror %s was asked for and could not be recorded: %w", mirrorURL, err)
		}
	}

	branch := "client/" + name
	if err := host.CreateClientBranch(ctx, branch); err != nil {
		return fmt.Errorf("create branch %s: %w", branch, err)
	}
	if err := syncengine.CloneClient(ctx, host.Bare, paths.Work, branch, sbGit.SessionIdentity(name, pin)); err != nil {
		return fmt.Errorf("check out %s: %w", branch, err)
	}
	return contracts.Install(paths.Work, pin)
}
