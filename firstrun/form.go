package firstrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/durability"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/starter"
	"github.com/nwylynko/clubhouse-cli/update"
)

var ErrCancelled = errors.New("setup cancelled")

const (
	langEmpty    = "empty"
	langDescribe = "describe"

	modeStart = "start"
	modeJoin  = "join"
	modeShare = "share"

	shareBranch = "branch"
	shareBox    = "share-box"
)

var (
	formTitle    = lipgloss.NewStyle().Bold(true)
	formDim      = lipgloss.NewStyle().Faint(true)
	formFocus    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("6"))
	formChosen   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	formDisabled = lipgloss.NewStyle().Faint(true).Strikethrough(true)
	formError    = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
)

type option struct {
	value, label, off, note string
}

type fieldKind int

const (
	kindChoice fieldKind = iota
	kindText
	kindButton
)

type field struct {
	key         string
	label       string
	kind        fieldKind
	options     []option
	sel         int
	text        string
	placeholder string
	hint        string
	err         string
}

type form struct {
	plan       Plan
	asked      map[string]bool
	remembered bool
	fields     []*field
	focus      int
	agentWas   string
	models     map[harness.Name][]string
	done       bool
	hits       []hit
}

// run shows the form until it is submitted (f.done), cancelled, or club gets a
// signal, which is a cancel too.
func (f *form) run(in io.Reader, out io.Writer) error {
	_, err := tea.NewProgram(f, tea.WithInput(in), tea.WithOutput(out),
		tea.WithAltScreen(), tea.WithMouseCellMotion()).Run()
	if errors.Is(err, tea.ErrInterrupted) {
		return nil
	}
	return err
}

func Form(in io.Reader, out io.Writer, base Plan, asked map[string]bool, remembered Remembered) (Plan, error) {
	p := base
	if remembered.Exists {
		p = remembered.apply(p)
	}
	f := newForm(p, asked, remembered.Exists)
	if err := f.run(in, out); err != nil {
		return p, err
	}
	if !f.done {
		fmt.Fprint(out, "\n  no worries — nothing was started. run `club` whenever you're ready.\n\n")
		return p, ErrCancelled
	}
	fmt.Fprint(out, f.summary())
	p = f.result()
	if p.MirrorURL != "" && !p.ShareRepo {
		if name, tok := MirrorCredential(); tok != "" {
			fmt.Fprintf(out, "  ✓ %s found — mirroring from this machine (the token never leaves it)\n", name)
		} else {
			fmt.Fprintf(out, "  ! no GitHub token here (GITHUB_TOKEN / GH_TOKEN) — the snapshot URL is saved,\n"+
				"    but mirroring waits until one is set\n")
		}
	}
	return p, nil
}

func JoinForm(in io.Reader, out io.Writer, problem string) (string, error) {
	f := &form{fields: []*field{
		pinField(),
		{key: "start", label: "join session", kind: kindButton},
	}}
	f.fields[0].err = problem
	if err := f.run(in, out); err != nil {
		return "", err
	}
	if !f.done {
		fmt.Fprint(out, "\n  no worries — nothing was joined. run `club join <pin>` when you have one.\n\n")
		return "", ErrCancelled
	}
	return f.fields[0].text, nil
}

func pinField() *field {
	return &field{key: "pin", label: "their PIN", kind: kindText,
		placeholder: "e.g. kx7m2p", hint: "the 6-character code on your teammate's screen after they ran `club` — you don't make one up"}
}

func newForm(p Plan, asked map[string]bool, remembered bool) *form {
	f := &form{plan: p, asked: asked, remembered: remembered, agentWas: p.Merger.Harness}

	mode := &field{key: "mode", label: "I want to", kind: kindChoice, options: []option{
		{value: modeStart, label: "start a new session in a new repo"},
		{value: modeJoin, label: "join a live session"},
	}, hint: "starting gives you a PIN to share · joining needs the PIN a teammate already has"}
	if p.Repo.Root != "" {
		mode.options = append([]option{{value: modeShare, label: "share this repo (" + filepath.Base(p.Repo.Root) + ")"}}, mode.options...)
		mode.hint = "sharing or starting gives you a PIN to share · joining needs the PIN a teammate already has"
	}
	f.fields = append(f.fields, mode, pinField())
	if len(p.Repo.Branches) > 1 {
		branch := &field{key: shareBranch, label: "branch", kind: kindChoice, hint: "the branch your team starts from"}
		for _, b := range p.Repo.Branches {
			branch.options = append(branch.options, option{value: b, label: b})
		}
		if p.Repo.MoreBranches {
			branch.hint += " · for one that isn't listed: " + update.Club("share --branch <name>")
		}
		f.fields = append(f.fields, branch)
	}

	if !asked[QAgents] {
		avail := harness.Available()
		var logins map[harness.Name]harness.Login
		done := make(chan struct{})
		go func() {
			f.models = harness.ListModels(context.Background(), avail)
			close(done)
		}()
		logins = harness.CheckLogins(context.Background(), avail)
		<-done
		agent := &field{key: QAgents, label: "agents", kind: kindChoice,
			hint: "they set up the repo, merge everyone's work and fix dev-server errors · you still code with whatever agent you like"}
		for _, a := range avail {
			o := option{value: string(a.Name), label: string(a.Name)}
			switch {
			case !a.Present:
				o.off = "not installed"
			case logins[a.Name].State == harness.LoggedOut:
				o.off = "not logged in — " + logins[a.Name].Fix()
			}
			agent.options = append(agent.options, o)
		}
		agent.sel = indexOf(agent.options, p.Merger.Harness)
		if agent.options[agent.sel].off != "" {
			agent.sel = firstOn(agent.options)
		}
		if agent.options[agent.sel].off != "" {
			agent.options = append(agent.options, option{value: "", label: "none"})
			agent.sel = len(agent.options) - 1
		}
		f.fields = append(f.fields, agent,
			&field{key: "model", label: "model", kind: kindChoice, text: p.Merger.Model,
				hint: "their jobs are small and frequent, so the top models are overkill"})
	}

	if !asked[QBox] {
		box := &field{key: QBox, label: "where", kind: kindChoice, options: []option{
			{value: "yes", label: "on a box we host"},
			{value: "no", label: "on our laptops"},
		}, hint: "a box runs the dev server and keeps going when every laptop closes; laptops share the work between you"}
		if remembered && !p.Box {
			box.sel = 1
		}
		if p.BoxesOff != "" {
			box.options[0].off = p.BoxesOff
			box.sel = 1
		}
		f.fields = append(f.fields, box)
		if p.Repo.Root != "" {
			where := *box
			where.key, where.options = shareBox, append([]option{}, box.options...)
			if !remembered {
				where.sel = 1
			}
			f.fields = append(f.fields, &where)
		}
	}

	switch {
	case p.Seeded && !asked[QBrief]:
		f.fields = append(f.fields, &field{key: QBrief, label: "turn it into", kind: kindText, text: p.Brief,
			placeholder: "leave the repo as-is", hint: "anything here lets the setup agent make one commit on top of your repo"})
	case !asked[QStarter] && !asked[QBrief]:
		lang := &field{key: "language", label: "language", kind: kindChoice,
			hint: "what the project is written in — the setup agent scaffolds it for you"}
		lang.options = append(lang.options, option{value: langEmpty, label: "empty project"})
		for _, l := range starter.Languages {
			lang.options = append(lang.options, option{value: l.Key, label: l.Label})
		}
		lang.options = append(lang.options, option{value: langDescribe, label: "describe it yourself"})
		lang.sel = 0
		if s, ok := starter.Lookup(p.Starter); ok {
			lang.sel = indexOf(lang.options, s.Lang)
		} else if p.Brief != "" {
			lang.sel = len(lang.options) - 1
		}
		f.fields = append(f.fields, lang,
			&field{key: QStarter, label: "framework", kind: kindChoice},
			&field{key: QBrief, label: "building", kind: kindText, text: p.Brief})
	case asked[QStarter] && !asked[QBrief] && p.Starter != "":
		f.fields = append(f.fields, &field{key: QBrief, label: "building", kind: kindText, text: p.Brief,
			placeholder: "just the starter", hint: "one line on what to build on top of the starter"})
	}

	if !asked[QMirror] {
		f.fields = append(f.fields, &field{key: QMirror, label: "github backup", kind: kindText, text: p.MirrorURL,
			placeholder: "off", hint: "optional git URL to snapshot to — `club export` copies your work out anytime"})
	}

	f.fields = append(f.fields, &field{key: "start", label: "start session", kind: kindButton})
	f.refresh()
	return f
}

func indexOf(opts []option, value string) int {
	for i, o := range opts {
		if o.value == value {
			return i
		}
	}
	return 0
}

func (f *form) get(key string) *field {
	for _, fl := range f.fields {
		if fl.key == key {
			return fl
		}
	}
	return nil
}

func (f *form) toolchain() starter.Toolchain {
	p := f.plan
	if b := f.get(QBox); b != nil {
		p.Box = b.options[b.sel].value == "yes"
	}
	return ToolchainFor(p)
}

func (f *form) refresh() {
	tc := f.toolchain()
	lang := f.get("language")
	if lang != nil {
		for i := range lang.options {
			o := &lang.options[i]
			o.off = ""
			if o.value != langEmpty && o.value != langDescribe {
				o.off = languageUnavailable(o.value, tc)
			}
		}
		fw := f.get(QStarter)
		prev := ""
		if len(fw.options) > 0 {
			prev = fw.options[fw.sel].value
		} else {
			prev = f.plan.Starter
		}
		fw.options = nil
		for _, s := range starter.ForLanguage(lang.options[lang.sel].value) {
			fw.options = append(fw.options, option{value: s.ID, label: s.Label, off: s.Unavailable(tc)})
		}
		fw.sel = indexOf(fw.options, prev)
		if len(fw.options) > 0 && fw.options[fw.sel].off != "" {
			fw.sel = firstOn(fw.options)
		}
		fw.hint = "which framework the setup agent starts from"

		brief := f.get(QBrief)
		switch lang.options[lang.sel].value {
		case langEmpty:
			brief.placeholder, brief.hint = "nothing yet", "optional — one line on what you're making"
		case langDescribe:
			brief.placeholder, brief.hint = "e.g. a plant tracker with photos", "describe it and the setup agent picks the stack"
		default:
			brief.placeholder, brief.hint = "just the starter", "optional — one line on what to build on top of the starter"
		}
	}
	if m := f.get("model"); m != nil {
		a := f.get(QAgents)
		h := a.options[a.sel].value
		prev := m.text
		if len(m.options) > 0 {
			prev = m.options[m.sel].value
		}
		m.options = nil
		list := f.models[harness.Name(h)]
		if len(list) == 0 {
			list = harness.SuggestedModels(harness.Name(h))
		}
		cheap := harness.CheapModel(harness.Name(h))
		if hasString(list, cheap) {
			m.options = append(m.options, option{value: cheap, label: cheap, note: "recommended — plenty for these jobs without burning through your plan"})
		}
		for _, s := range list {
			if s != cheap || !hasString(list, cheap) {
				m.options = append(m.options, option{value: s, label: s})
			}
		}
		if saved := f.plan.Merger.Model; saved != "" && h == f.agentWas && !hasValue(m.options, saved) && len(f.models[harness.Name(h)]) == 0 {
			m.options = append(m.options, option{value: saved, label: saved})
		}
		m.sel = indexOf(m.options, prev)
	}
}

func hasString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func hasValue(opts []option, value string) bool {
	for _, o := range opts {
		if o.value == value {
			return true
		}
	}
	return false
}

func firstOn(opts []option) int {
	for i, o := range opts {
		if o.off == "" {
			return i
		}
	}
	return 0
}

func (f *form) joining() bool {
	m := f.get("mode")
	return m == nil || m.options[m.sel].value == modeJoin
}

func (f *form) sharing() bool {
	m := f.get("mode")
	return m != nil && m.options[m.sel].value == modeShare
}

func (f *form) visible(fl *field) bool {
	switch fl.key {
	case "mode", "start":
		return true
	case "pin":
		return f.joining()
	}
	if f.joining() {
		return false
	}
	switch fl.key {
	case shareBranch, shareBox:
		return f.sharing()
	case QBox, "language", QBrief, QMirror:
		return !f.sharing()
	case QStarter:
		if f.sharing() {
			return false
		}
		return len(fl.options) > 0
	case "model":
		return len(fl.options) > 0
	}
	return true
}

func (f *form) move(d int) {
	for i := f.focus + d; i >= 0 && i < len(f.fields); i += d {
		if f.visible(f.fields[i]) {
			f.focus = i
			return
		}
	}
}

func (f *form) Init() tea.Cmd { return nil }

func (f *form) step(fl *field, d int) {
	for s := fl.sel + d; s >= 0 && s < len(fl.options); s += d {
		if fl.options[s].off == "" {
			fl.sel = s
			f.refresh()
			return
		}
	}
}

func (f *form) submit() (tea.Model, tea.Cmd) {
	if f.joining() {
		pin := f.get("pin")
		code, err := ParsePIN(pin.text)
		if err != "" {
			pin.err = err
			f.focus = f.indexOfKey("pin")
			return f, nil
		}
		pin.text = code
	}
	if m := f.get(QMirror); m != nil && f.visible(m) && durability.BackupAddressHasLogin(m.text) {
		m.err = "leave out the login and set GITHUB_TOKEN instead"
		f.focus = f.indexOfKey(QMirror)
		return f, nil
	}
	f.done = true
	return f, tea.Quit
}

func (f *form) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.MouseMsg:
		return f.click(m)
	case tea.KeyMsg:
		return f.key(m)
	}
	return f, nil
}

func (f *form) click(m tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.Action != tea.MouseActionPress || m.Button != tea.MouseButtonLeft {
		return f, nil
	}
	if m.Y < 0 || m.Y >= len(f.hits) || f.hits[m.Y].field < 0 {
		return f, nil
	}
	h := f.hits[m.Y]
	f.focus = h.field
	fl := f.fields[h.field]
	if fl.kind == kindButton {
		return f.submit()
	}
	if h.option >= 0 && fl.options[h.option].off == "" {
		fl.sel = h.option
		f.refresh()
	}
	return f, nil
}

func (f *form) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	fl := f.fields[f.focus]
	switch k.Type {
	case tea.KeyCtrlC, tea.KeyEsc, tea.KeyCtrlD:
		return f, tea.Quit
	case tea.KeyShiftTab:
		f.move(-1)
	case tea.KeyTab:
		f.move(1)
	case tea.KeyUp:
		if fl.kind == kindChoice {
			f.step(fl, -1)
		} else {
			f.move(-1)
		}
	case tea.KeyDown:
		if fl.kind == kindChoice {
			f.step(fl, 1)
		} else {
			f.move(1)
		}
	case tea.KeyEnter:
		if fl.kind == kindButton || (fl.key == "pin" && f.joining()) {
			return f.submit()
		}
		f.move(1)
	case tea.KeyBackspace:
		if fl.kind == kindText && fl.text != "" {
			r := []rune(fl.text)
			fl.text = string(r[:len(r)-1])
		}
	case tea.KeyCtrlU:
		if fl.kind == kindText {
			fl.text = ""
		}
	case tea.KeySpace:
		if fl.kind == kindText {
			fl.text += " "
		}
	case tea.KeyRunes:
		if fl.kind == kindText {
			fl.text += string(k.Runes)
		}
	}
	if (fl.key == "pin" || fl.key == QMirror) && k.Type != tea.KeyEnter {
		fl.err = ""
	}
	return f, nil
}

func (f *form) indexOfKey(key string) int {
	for i, fl := range f.fields {
		if fl.key == key {
			return i
		}
	}
	return 0
}

func ParsePIN(s string) (string, string) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", "paste the PIN your teammate shared"
	}
	fields := strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '/' || r == '|' })
	for i := len(fields) - 1; i >= 0; i-- {
		if controlplane.ValidatePIN(fields[i]) == nil {
			return fields[i], ""
		}
	}
	return "", "that doesn't look like a PIN — it's 6 lowercase letters and numbers, like kx7m2p"
}

type hit struct{ field, option int }

type canvas struct {
	lines []string
	hits  []hit
}

func (c *canvas) add(line string, field, option int) {
	c.lines = append(c.lines, line)
	c.hits = append(c.hits, hit{field, option})
}

func (c *canvas) text(s string) {
	for _, l := range strings.Split(s, "\n") {
		c.add(l, -1, -1)
	}
}

const indent = "                  "

func (f *form) View() string {
	var c canvas
	c.text("\n  " + formTitle.Render("welcome to Clubhouse.sh") + "\n")
	if f.joining() {
		c.text("  Clubhouse lets you, your teammates and all of your agents build one shared\n" +
			"  project at once. to join, you need the PIN from whoever started the session.\n")
	} else if f.sharing() {
		c.text("  Clubhouse lets you, your teammates and all of your agents build one shared\n" +
			"  project at once. here's the whole setup for sharing this repo — change\n" +
			"  anything you like, then share. you'll get a PIN to share with your team.")
		if f.plan.Repo.Unborn {
			c.text("  nothing is committed yet, so club asks before it commits what's here.")
		} else {
			c.text("  only what's committed is shared. env and secret files are left out.")
		}
		if f.remembered {
			c.text(formDim.Render("  (filled in from your last session on this machine)"))
		}
		c.text("")
	} else {
		c.text("  Clubhouse lets you, your teammates and all of your agents build one shared\n" +
			"  project at once. here's the whole setup for a new session — change anything\n" +
			"  you like, then start. you'll get a PIN to share with your team.")
		if f.remembered {
			c.text(formDim.Render("  (filled in from your last session on this machine)"))
		}
		c.text("")
	}
	for i, fl := range f.fields {
		if !f.visible(fl) {
			continue
		}
		focused := i == f.focus
		if fl.key == QAgents {
			c.text("")
			c.text("    " + formDim.Render("clubhouse's agents — they work in the background while you build"))
		}
		if fl.kind == kindButton {
			btn := "[ start session ]"
			if f.joining() {
				btn = "[ join session ]"
			} else if f.sharing() {
				btn = "[ share this repo ]"
			}
			if focused {
				btn = formFocus.Render("› " + btn)
			} else {
				btn = "  " + btn
			}
			c.text("")
			c.add("  "+btn, i, -1)
			continue
		}
		cursor := "  "
		label := fmt.Sprintf("%-14s", fl.label)
		if focused {
			cursor = formFocus.Render("› ")
			label = formFocus.Render(label)
		}
		if focused && fl.kind == kindChoice && len(fl.options) > 1 {
			c.add("  "+cursor+label, i, -1)
			for j, o := range fl.options {
				var line string
				switch {
				case o.off != "":
					line = "  " + formDisabled.Render(o.label) + formDim.Render("  "+o.off)
				case j == fl.sel:
					line = formChosen.Render("● " + o.label)
				default:
					line = "○ " + o.label
				}
				if o.note != "" && o.off == "" {
					line += formDim.Render("  " + o.note)
				}
				c.add("    "+indent+line, i, j)
			}
		} else {
			c.add("  "+cursor+label+f.value(fl, focused), i, -1)
		}
		if fl.err != "" {
			c.add(indent+"  "+formError.Render(fl.err), i, -1)
		} else if focused && fl.hint != "" {
			c.add(indent+"  "+formDim.Render(fl.hint), i, -1)
		}
	}
	c.text("\n  " + formDim.Render("↑/↓ choose · enter next · shift+tab back · or click · esc to quit"))
	f.hits = c.hits
	return strings.Join(c.lines, "\n")
}

func (f *form) summary() string {
	var b strings.Builder
	b.WriteString("\n")
	for _, fl := range f.fields {
		if fl.kind == kindButton || !f.visible(fl) {
			continue
		}
		fmt.Fprintf(&b, "    %-14s%s\n", fl.label, f.value(fl, false))
	}
	return b.String()
}

func (f *form) value(fl *field, focused bool) string {
	switch fl.kind {
	case kindChoice:
		return fl.options[fl.sel].label
	case kindText:
		if fl.text == "" {
			if focused {
				return "█ " + formDim.Render(fl.placeholder)
			}
			ph, _, _ := strings.Cut(fl.placeholder, " (")
			return formDim.Render(ph)
		}
		if focused {
			return fl.text + "█"
		}
		return fl.text
	}
	return ""
}

func (f *form) result() Plan {
	if f.joining() {
		return Plan{JoinPIN: f.get("pin").text}
	}
	p := f.plan
	if a := f.get(QAgents); a != nil {
		h := a.options[a.sel].value
		model := ""
		if m := f.get("model"); len(m.options) > 0 {
			model = m.options[m.sel].value
		}
		if h == "" || h != f.agentWas || model != p.Merger.Model {
			p.SetAllAgents(Agent{Harness: h, Model: model})
		}
	}
	box := f.get(QBox)
	if f.sharing() {
		box = f.get(shareBox)
	}
	if box != nil {
		p.Box = box.options[box.sel].value == "yes"
		if !p.Box {
			p.BoxTarget = ""
		}
	}
	if f.sharing() {
		p.ShareRepo = true
		if b := f.get(shareBranch); b != nil {
			p.ShareBranch = b.options[b.sel].value
		}
		return p
	}
	if lang := f.get("language"); lang != nil {
		brief := strings.TrimSpace(f.get(QBrief).text)
		switch v := lang.options[lang.sel].value; v {
		case langEmpty:
			p.Starter, p.Brief = "", brief
		case langDescribe:
			p.Starter, p.Brief = "", brief
		default:
			fw := f.get(QStarter)
			p.Starter, p.Brief = fw.options[fw.sel].value, brief
		}
	} else if b := f.get(QBrief); b != nil {
		p.Brief = strings.TrimSpace(b.text)
	}
	if m := f.get(QMirror); m != nil {
		p.MirrorURL = strings.TrimSpace(m.text)
	}
	return p
}
