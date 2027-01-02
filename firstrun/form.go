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
	"github.com/charmbracelet/x/ansi"

	"github.com/nwylynko/clubhouse-cli/controlplane"
	"github.com/nwylynko/clubhouse-cli/durability"
	"github.com/nwylynko/clubhouse-cli/harness"
	"github.com/nwylynko/clubhouse-cli/starter"
	"github.com/nwylynko/clubhouse-cli/update"
)

var ErrCancelled = errors.New("setup cancelled")

const (
	modeStart = "start"
	modeJoin  = "join"
	modeShare = "share"

	shareBranch = "branch"

	defaultWidth = 80
	narrowWidth  = 64
	valueColumn  = 26
	stackColumn  = 6
)

var wordmark = []string{
	"       ██        ██",
	"▄████  ██ ██  ██ █████▄",
	"██     ██ ██  ██ ██  ██",
	"▀████  ██ ▀█████ █████▀ ",
}

const wordmarkDot = "██"

var (
	formAccent = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.AdaptiveColor{Light: "#1b7a4b", Dark: "#5cc48f"})
	formTitle  = lipgloss.NewStyle().Bold(true)
	formDim    = lipgloss.NewStyle().Faint(true)
	formCursor = lipgloss.NewStyle().Reverse(true)
	formError  = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
)

type option struct {
	value, label, off string
	agent             Agent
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
	typing      string
	example     string
	more        string
	err         string
}

type form struct {
	plan          Plan
	fields        []*field
	focus         int
	agentWas      int
	boxAnswered   bool
	width, height int
	done          bool
	hits          []hit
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
	f := newForm(base, asked, remembered)
	if err := f.run(in, out); err != nil {
		return f.plan, err
	}
	if !f.done {
		fmt.Fprint(out, "\n  no worries — nothing was started. run `club` whenever you're ready.\n\n")
		return f.plan, ErrCancelled
	}
	fmt.Fprint(out, f.summary())
	p := f.result()
	sayMirrorCredential(out, p)
	return p, nil
}

func JoinForm(in io.Reader, out io.Writer, problem string) (string, error) {
	f := &form{fields: []*field{
		pinField(),
		{key: "start", kind: kindButton},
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
	return &field{key: "pin", label: "PIN", kind: kindText, placeholder: "the code on your teammate's screen, like kx7m2p"}
}

func newForm(p Plan, asked map[string]bool, remembered Remembered) *form {
	if remembered.Exists {
		p = remembered.apply(p, asked)
	}
	f := &form{plan: p, boxAnswered: asked[QBox]}

	mode := &field{key: "mode", kind: kindChoice, options: []option{
		{value: modeStart, label: "Start a new session"},
		{value: modeJoin, label: "Join a live session"},
	}}
	if p.Repo.Root != "" {
		mode.options = append([]option{{value: modeShare, label: "Share this repo (" + filepath.Base(p.Repo.Root) + ")"}}, mode.options...)
	}
	f.fields = append(f.fields, mode, pinField())
	if len(p.Repo.Branches) > 1 {
		branch := &field{key: shareBranch, label: "Branch", kind: kindChoice}
		for _, b := range p.Repo.Branches {
			branch.options = append(branch.options, option{value: b, label: b})
		}
		if p.Repo.MoreBranches {
			branch.more = "another one: " + update.Club("share --branch <name>")
		}
		f.fields = append(f.fields, branch)
	}

	if !asked[QAgents] {
		agents := agentField(p.Merger)
		f.agentWas = agents.sel
		if agents.options[agents.sel].agent != p.Merger {
			f.agentWas = -1
		}
		f.fields = append(f.fields, agents)
	}

	if !asked[QBox] && (p.Repo.Root != "" || p.Seeded) {
		server := &field{key: QBox, label: "Dev Server", kind: kindChoice, options: []option{
			{value: "yes", label: "Remote Cloud Dev Container", off: p.BoxesOff},
			{value: "no", label: "Just on our laptops"},
		}}
		if !p.Box || p.BoxesOff != "" {
			server.sel = 1
		}
		f.fields = append(f.fields, server)
	}

	if !asked[QBrief] {
		prompt := &field{key: QBrief, label: "Initial Prompt", kind: kindText, text: p.Brief}
		s, started := starter.Lookup(p.Starter)
		switch {
		case p.Seeded:
			prompt.placeholder = "Leave empty to keep the repo as it is"
			f.fields = append(f.fields, prompt)
		case started:
			prompt.placeholder = "What are you building with " + s.Label + "?"
			f.fields = append(f.fields, prompt)
		case !asked[QStarter]:
			prompt.placeholder = "What are you building, and what should it run on?"
			prompt.example = "e.g. a plant tracker on Next.js, a chat bot in Go"
			f.fields = append(f.fields, prompt)
		}
	}

	if !asked[QMirror] {
		f.fields = append(f.fields, &field{key: QMirror, label: "Sync to a GitHub repo", kind: kindText, text: p.MirrorURL,
			placeholder: "off", typing: "paste the repo's URL"})
	}

	f.fields = append(f.fields, &field{key: "start", kind: kindButton})
	return f
}

func agentField(was Agent) *field {
	fl := &field{key: QAgents, label: "Helper Agents", kind: kindChoice}
	avail := harness.Available()
	logins := harness.CheckLogins(context.Background(), avail)
	cheaper := -1
	for _, a := range avail {
		if !a.Present {
			continue
		}
		off := ""
		if logins[a.Name].State == harness.LoggedOut {
			off = "log in: " + harness.LoginCommand(a.Name)
		}
		known := was.Model == "" || was.Harness != string(a.Name)
		for _, h := range harness.Helpers {
			if h.Harness != a.Name {
				continue
			}
			if h.Cheaper && off == "" && cheaper < 0 {
				cheaper = len(fl.options)
			}
			known = known || h.Model == was.Model
			fl.options = append(fl.options, option{label: h.Label(), off: off, agent: Agent{Harness: string(h.Harness), Model: h.Model}})
		}
		if !known {
			fl.options = append(fl.options, option{label: was.String(), off: off, agent: was})
		}
	}
	if cheaper < 0 {
		fl.options = append(fl.options, option{label: Agent{}.String()})
		cheaper = len(fl.options) - 1
	}
	fl.sel = cheaper
	for i, o := range fl.options {
		if o.off != "" || o.agent.Harness != was.Harness {
			continue
		}
		if o.agent.Model == was.Model || was.Model == "" && harness.IsCheaper(harness.Name(o.agent.Harness), o.agent.Model) {
			fl.sel = i
		}
	}
	return fl
}

func (f *form) get(key string) *field {
	for _, fl := range f.fields {
		if fl.key == key {
			return fl
		}
	}
	return nil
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
	case shareBranch:
		return f.sharing()
	case QBox:
		return f.sharing() || f.plan.Seeded
	case QBrief, QMirror:
		return !f.sharing()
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
	case tea.WindowSizeMsg:
		f.width, f.height = m.Width, m.Height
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
	if h.option >= 0 && m.X >= h.from && fl.options[h.option].off == "" {
		fl.sel = h.option
	}
	return f, nil
}

var lineBreaks = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ")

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
			fl.text += lineBreaks.Replace(string(k.Runes))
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

type hit struct{ field, option, from int }

type canvas struct {
	lines []string
	hits  []hit
}

func (c *canvas) add(line string, h hit) {
	c.lines = append(c.lines, line)
	c.hits = append(c.hits, h)
}

func (c *canvas) text(lines ...string) {
	for _, l := range lines {
		c.add(l, hit{field: -1, option: -1})
	}
}

func (f *form) columns() int {
	if f.width > 0 {
		return f.width
	}
	return defaultWidth
}

func wrap(s string, width int) []string {
	return strings.Split(ansi.Wrap(s, max(width, 1), ""), "\n")
}

func (f *form) View() string {
	var body canvas
	for i, fl := range f.fields {
		if !f.visible(fl) {
			continue
		}
		switch {
		case fl.key == "mode":
			f.drawMode(&body, i)
		case fl.kind == kindButton:
			f.drawNotices(&body)
			f.drawButton(&body, i)
		default:
			f.drawField(&body, i)
		}
	}
	body.text("")
	for _, l := range wrap("↑/↓ choose · enter next · esc to quit", f.columns()-2) {
		body.text("  " + formDim.Render(l))
	}

	var c canvas
	c.text("")
	if f.height == 0 || len(body.lines)+len(wordmark)+2 <= f.height {
		for i, l := range wordmark {
			if i == len(wordmark)-1 {
				l += formAccent.Render(wordmarkDot)
			}
			c.text("  " + l)
		}
	} else {
		c.text("  " + formTitle.Render("club") + formAccent.Render("."))
	}
	c.text("")
	f.hits = append(c.hits, body.hits...)
	return strings.Join(append(c.lines, body.lines...), "\n")
}

func (f *form) drawMode(c *canvas, i int) {
	fl := f.fields[i]
	for j, o := range fl.options {
		line := "  " + formDim.Render(o.label)
		switch {
		case j == fl.sel && i == f.focus:
			line = formAccent.Render("› " + o.label)
		case j == fl.sel:
			line = "  " + o.label
		}
		c.add(line, hit{field: i, option: j})
	}
	c.text("")
}

func (f *form) drawButton(c *canvas, i int) {
	label := "[ start session ]"
	if f.joining() {
		label = "[ join session ]"
	} else if f.sharing() {
		label = "[ share this repo ]"
	}
	c.text("")
	if i == f.focus {
		c.add(formAccent.Render("› "+label), hit{field: i, option: -1})
	} else {
		c.add("  "+label, hit{field: i, option: -1})
	}
}

func (f *form) drawNotices(c *canvas) {
	var notices []string
	switch {
	case f.joining():
	case f.sharing():
		notices = append(notices, "Only committed files are shared, without env and secret files.")
		if f.plan.Repo.Unborn {
			notices = append(notices, "Nothing is committed yet, so club asks before the first commit.")
		}
	case f.plan.BoxesOff != "" && !f.boxAnswered && !f.plan.Seeded:
		notices = append(notices, cloudOffLine(f.plan))
	}
	if len(notices) > 0 {
		c.text("")
	}
	for _, n := range notices {
		for _, l := range wrap(n, f.columns()-2) {
			c.text("  " + l)
		}
	}
}

func cloudOffLine(p Plan) string {
	return "Cloud dev containers are " + p.BoxesOff + ", so this session runs on your laptops."
}

func (f *form) drawField(c *canvas, i int) {
	fl, focused := f.fields[i], i == f.focus
	type row struct {
		bullet, text string
		option       int
	}
	col := valueColumn
	if f.columns() < narrowWidth {
		col = stackColumn
	}
	room := f.columns() - col
	var rows []row
	add := func(text string, style func(...string) string, option int) {
		for _, l := range wrap(text, room) {
			rows = append(rows, row{bullet: "  ", text: style(l), option: option})
		}
	}
	plain := func(s ...string) string { return strings.Join(s, " ") }

	switch {
	case fl.kind == kindText && fl.text != "" && focused:
		room--
		add(fl.text, plain, -1)
		rows[len(rows)-1].text += formCursor.Render(" ")
	case fl.kind == kindText && fl.text != "":
		add(fl.text, plain, -1)
	case fl.kind == kindText && focused:
		text := fl.placeholder
		if fl.typing != "" {
			text = fl.typing
		}
		add(text, plain, -1)
		for j := range rows {
			if j > 0 {
				rows[j].text = formDim.Render(rows[j].text)
				continue
			}
			first, rest := rows[0].text[:1], rows[0].text[1:]
			rows[0].text = formCursor.Render(first) + formDim.Render(rest)
		}
		if fl.example != "" {
			add(fl.example, formDim.Render, -1)
		}
	case fl.kind == kindText:
		add(fl.placeholder, formDim.Render, -1)
	case focused:
		for j, line := range optionLines(fl) {
			at := len(rows)
			switch {
			case fl.options[j].off != "":
				add(line, formDim.Render, j)
			case j == fl.sel:
				add(line, formAccent.Render, j)
				rows[at].bullet = formAccent.Render("● ")
			default:
				add(line, plain, j)
				rows[at].bullet = "○ "
			}
		}
		if fl.more != "" {
			add(fl.more, formDim.Render, -1)
		}
	default:
		add(fl.options[fl.sel].label, plain, -1)
	}
	if fl.err != "" {
		add(fl.err, formError.Render, -1)
	}

	label := "  " + fl.label
	if focused {
		label = formAccent.Render("› " + fl.label)
	}
	if col == stackColumn {
		c.add(label, hit{field: i, option: -1})
		label = ""
	}
	for j, r := range rows {
		gap := strings.Repeat(" ", col-2)
		if j == 0 && label != "" {
			gap = label + strings.Repeat(" ", col-4-len([]rune(fl.label)))
		}
		c.add(gap+r.bullet+r.text, hit{field: i, option: r.option, from: col - 2})
	}
}

func optionLines(fl *field) []string {
	wide := 0
	for _, o := range fl.options {
		wide = max(wide, len([]rune(o.label)))
	}
	var out []string
	for _, o := range fl.options {
		if o.off != "" {
			out = append(out, fmt.Sprintf("%-*s   %s", wide, o.label, o.off))
			continue
		}
		out = append(out, o.label)
	}
	return out
}

func (f *form) summary() string {
	var b strings.Builder
	b.WriteString("\n")
	for _, fl := range f.fields {
		if fl.kind == kindButton || !f.visible(fl) {
			continue
		}
		value := fl.text
		if fl.kind == kindChoice {
			value = fl.options[fl.sel].label
		}
		switch {
		case fl.key == "mode":
			fmt.Fprintf(&b, "  %s\n", value)
		case value != "":
			fmt.Fprintf(&b, "  %-*s%s\n", valueColumn-2, fl.label, value)
		}
	}
	return b.String()
}

func (f *form) result() Plan {
	if f.joining() {
		return Plan{JoinPIN: f.get("pin").text}
	}
	p := f.plan
	if a := f.get(QAgents); a != nil && a.sel != f.agentWas {
		p.SetAllAgents(a.options[a.sel].agent)
	}
	if b := f.get(QBox); b != nil && f.visible(b) {
		p.Box = b.options[b.sel].value == "yes"
	} else if !f.boxAnswered {
		p.Box = p.BoxesOff == ""
	}
	if !p.Box && !f.boxAnswered {
		p.BoxTarget = ""
	}
	if f.sharing() {
		p.ShareRepo = true
		if b := f.get(shareBranch); b != nil {
			p.ShareBranch = b.options[b.sel].value
		}
		return p
	}
	if b := f.get(QBrief); b != nil {
		p.Brief = strings.TrimSpace(b.text)
	}
	if m := f.get(QMirror); m != nil {
		p.MirrorURL = strings.TrimSpace(m.text)
	}
	return p
}
