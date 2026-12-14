package admission

import (
	"context"
	"fmt"
	"strings"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/logx"
	"github.com/nwylynko/clubhouse-cli/update"
)

func LogEvents(events []controlplane.Event) {
	if len(events) == 0 {
		return
	}
	log := logx.New("admission")
	for _, e := range events {
		switch e.Kind {
		case "member.knock":
			verified, _ := e.Payload["verified"].(bool)
			who := controlplane.MemberLabel(payload(e, "name"), verified, payload(e, "accountName"))
			if m := payload(e, "machine"); m != "" {
				who += "@" + m
			}
			if note := controlplane.SignInNote(verified); note != "" {
				who += " (" + note + ")"
			}
			log.Infof("join request from %s — `%s`", who, update.Club("members accept "+payload(e, "id")))
		case "member.declined":
			log.Infof("join request from %s declined", payload(e, "name"))
		case controlplane.EventMemberWithdrawn:
			log.Infof("join request from %s withdrawn", payload(e, "name"))
		case "member.joined":
			if payload(e, "acceptedBy") == "" {
				continue
			}
			log.Infof("accepted %s into the session", payload(e, "name"))
		}
	}
}

func payload(e controlplane.Event, key string) string {
	s, _ := e.Payload[key].(string)
	return strings.TrimSpace(s)
}

func WaitLine(pin string, acceptors []string) string {
	who := strings.Join(acceptors, ", ")
	if who == "" {
		return fmt.Sprintf("waiting to be let into %s — nobody is in this session right now, so you get in once someone who was in it comes back and accepts", pin)
	}
	return fmt.Sprintf("waiting to be let into %s — anyone already in the session can accept (%s)", pin, who)
}

type Log struct {
	Control *controlplane.Client
	PIN     string
	cursor  int64
}

func (l *Log) Stream(events []controlplane.Event) {
	l.advance(events)
	LogEvents(events)
}

func (l *Log) Poll(ctx context.Context) {
	if l == nil || l.Control == nil || l.PIN == "" {
		return
	}
	events, err := l.Control.EventsSince(ctx, l.PIN, l.cursor)
	if err != nil || len(events) == 0 {
		return
	}
	l.advance(events)
	LogEvents(events)
}

func (l *Log) advance(events []controlplane.Event) {
	for _, e := range events {
		if e.Seq > l.cursor {
			l.cursor = e.Seq
		}
	}
}
