package joindaemon

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/detect"
	"github.com/nwylynko/clubhouse-cli/hoststart"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/session"
)

var ErrNoCopyHere = errors.New("there's no session with that PIN on this machine")

var ErrNoSuchSession = errors.New("that session doesn't exist")

type Resumed struct {
	Live    bool
	Message string
}

func HasCopyHere(pin string) bool {
	p := session.ForPin(pin)
	return isRepo(p.Work) && isRepo(p.Main)
}

func Resume(ctx context.Context, opt Options) (Resumed, error) {
	if err := controlplane.ValidatePIN(opt.PIN); err != nil {
		return Resumed{}, err
	}
	pin := opt.PIN
	if _, err := session.MigrateLayout(pin); err != nil {
		return Resumed{}, err
	}
	if !HasCopyHere(pin) {
		return Resumed{}, fmt.Errorf("can't resume %s: %w", pin, ErrNoCopyHere)
	}
	if err := noDaemonRunningHere(pin); err != nil {
		return Resumed{}, err
	}
	name := opt.Name
	if name == "" {
		name = session.DefaultMemberName()
	}
	client := opt.Control
	if client == nil {
		client = controlplane.NewClient(controlplane.BaseURL(""))
	}
	hostname, _ := os.Hostname()
	stack := detect.Probe().DefaultStack()
	res, err := client.Revive(ctx, controlplane.ClaimRequest{
		PIN: pin, HostMachine: hostname, MemberName: name, MemberRole: controlplane.RoleClient,
		Stack: &controlplane.StackInfo{Runtime: stack.Runtime, Version: stack.Version, PkgMgr: stack.PkgMgr},
	})
	switch {
	case errors.Is(err, controlplane.ErrSessionLive):
		return Resumed{Live: true}, nil
	case errors.Is(err, controlplane.ErrNoSession):
		return Resumed{}, fmt.Errorf("can't resume %s: %w", pin, ErrNoSuchSession)
	case err != nil:
		return Resumed{}, fmt.Errorf("resume %s: %w", pin, err)
	}
	log := logx.New("resume")
	paths := session.ForPin(pin)
	if err := os.Remove(paths.Cursors); err != nil && !os.IsNotExist(err) {
		log.Warnf("could not reset %s: %v", paths.Cursors, err)
	}
	_ = session.ClearRequestID(pin)
	_ = session.ClearDeclined(pin)
	hoststart.PublishAgents(ctx, client, pin, hoststart.Options{Conductor: UsableHarness(ctx)})
	return Resumed{Message: res.Message}, nil
}

func endedText(pin string) string {
	if HasCopyHere(pin) {
		return fmt.Sprintf("this session has ended — `club resume %s` brings it back from this machine's copy", pin)
	}
	return "this session has ended"
}
