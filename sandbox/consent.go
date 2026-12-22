package sandbox

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

type Choice string

const (
	NoChoice     Choice = ""
	ChoseInstall Choice = "install"
	ChoseOff     Choice = "off"
)

type Decision int

const (
	Skip Decision = iota
	InstallNow
)

func (d Decision) String() string {
	return [...]string{"skip", "install"}[d]
}

func ParseChoice(v string) (Choice, bool) {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "":
		return NoChoice, true
	case "install":
		return ChoseInstall, true
	case "off":
		return ChoseOff, true
	}
	return NoChoice, false
}

func Decide(env, flag string, remembered Choice) Decision {
	e, _ := ParseChoice(env)
	f, _ := ParseChoice(flag)
	switch {
	case e == ChoseOff, f == ChoseOff:
		return Skip
	case e == ChoseInstall, f == ChoseInstall:
		return InstallNow
	case remembered == ChoseOff:
		return Skip
	}
	return InstallNow
}

func WantsInstall(m Machine) bool {
	return Decide(m.Getenv(EnvVar), "", Remembered(m.ClubHome)) == InstallNow
}

func choiceFile(clubHome string) string {
	return filepath.Join(clubHome, "tools", "srt", "choice.json")
}

func Remembered(clubHome string) Choice {
	b, err := os.ReadFile(choiceFile(clubHome))
	if err != nil {
		return NoChoice
	}
	var v struct {
		Choice Choice `json:"choice"`
	}
	if json.Unmarshal(b, &v) != nil {
		return NoChoice
	}
	if c, ok := ParseChoice(string(v.Choice)); ok {
		return c
	}
	return NoChoice
}

func Remember(clubHome string, c Choice) error {
	if err := os.MkdirAll(filepath.Dir(choiceFile(clubHome)), 0o755); err != nil {
		return err
	}
	return writeJSON(choiceFile(clubHome), map[string]Choice{"choice": c})
}

func Offer(ctx context.Context, m Machine) (bool, Report) {
	if r, ok := precheck(ctx, m); !ok {
		return false, r
	}
	return true, Report{}
}
