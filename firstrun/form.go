package firstrun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"slices"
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
	text        *textBox
	top         int
	placeholder string
	typing      string
	example     string
	more        string
	err         string
	touched     bool
}

type form struct {
	ctx       context.Context
	checks    Checks
	waiting   map[check]bool
	logins    map[harness.Name]harness.Login
	serverErr error
	guessed   map[string]bool
	starting  bool
	pressed   Plan
	stopped   string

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

// Form opens the setup screen at once and runs the checks behind it. The plan
// it returns is checked: nothing it needs is logged out, full or unreachable.
func Form(ctx context.Context, in io.Reader, out io.Writer, base Plan, asked map[string]bool, remembered Remembered, checks Checks) (Plan, error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	f := newForm(base, asked, remembered)
	f.ctx, f.checks = ctx, checks
	return f.ask(in, out)
}

func (f *form) ask(in io.Reader, out io.Writer) (Plan, error) {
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
	return f.fields[0].text.value(), nil
}

func pinField() *field {
	return &field{key: "pin", label: "PIN", kind: kindText, text: newTextBox(""), placeholder: "the code on your teammate's screen, like kx7m2p"}
}

func newForm(p Plan, asked map[string]bool, remembered Remembered) *form {
	if remembered.Exists {
		p = remembered.apply(p, asked)
	}
	f := &form{plan: p, boxAnswered: asked[QBox], waiting: map[check]bool{}, guessed: map[string]bool{}}
	for _, role := range []string{QMerger, QWatcher, QSetup} {
		f.guessed[role] = asked[QAgents] && !asked[role]
	}

	mode := &field{key: "mode", kind: kindChoice, options: []option{
		{value: modeStart, label: "Start a new session"},
		{value: modeJoin, label: "Join a live session"},
	}}
	if p.Repo.Root != "" {
		mode.options = append([]option{{value: modeShare, label: "Share this repo (" + filepath.Base(p.Repo.Root) + ")"}}, mode.options...)
	}
	f.fields = append(f.fields, mode, pinField())
	if p.Repo.Root != "" {
		branch := &field{key: shareBranch, label: "Branch", kind: kindChoice}
		branch.offerBranches(p.Repo)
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
		prompt := &field{key: QBrief, label: "Initial Prompt", kind: kindText, text: newTextBox(p.Brief)}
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
		f.fields = append(f.fields, &field{key: QMirror, label: "Sync to a GitHub repo", kind: kindText, text: newTextBox(p.MirrorURL),
			placeholder: "off", typing: "paste the repo's URL"})
	}

	f.fields = append(f.fields, &field{key: "start", kind: kindButton})
	return f
}

func (fl *field) offerBranches(r RepoOffer) {
	fl.options, fl.more = nil, ""
	for _, b := range r.Branches {
		fl.options = append(fl.options, option{value: b, label: b})
	}
	if r.MoreBranches {
		fl.more = "another one: " + update.Club("share --branch <name>")
	}
}

func agentField(was Agent) *field {
	fl := &field{key: QAgents, label: "Helper Agents", kind: kindChoice}
	for _, a := range harness.Available() {
		if !a.Present {
			continue
		}
		known := was.Model == "" || was.Harness != string(a.Name)
		for _, h := range harness.Helpers {
			if h.Harness != a.Name {
				continue
			}
			known = known || h.Model == was.Model
			fl.options = append(fl.options, option{label: h.Label(), agent: Agent{Harness: string(h.Harness), Model: h.Model}})
		}
		if !known {
			fl.options = append(fl.options, option{label: was.String(), agent: was})
		}
	}
	fl.offerNone()
	fl.sel = fl.suggested(was)
	return fl
}

// offerNone adds "none" when it is the only entry left to pick.
func (fl *field) offerNone() {
	if !slices.ContainsFunc(fl.options, func(o option) bool { return o.off == "" }) {
		fl.options = append(fl.options, option{label: Agent{}.String()})
	}
}

func (fl *field) markLoggedOut(logins map[harness.Name]harness.Login) {
	for i, o := range fl.options {
		n := harness.Name(o.agent.Harness)
		fl.options[i].off = ""
		if n != "" && logins[n].State == harness.LoggedOut {
			fl.options[i].off = "log in: " + harness.LoginCommand(n)
		}
	}
	fl.offerNone()
}

// suggested is last time's agent if it can be used, or else the first cheaper one.
func (fl *field) suggested(was Agent) int {
	sel := slices.IndexFunc(fl.options, func(o option) bool {
		return o.off == "" && harness.IsCheaper(harness.Name(o.agent.Harness), o.agent.Model)
	})
	if sel < 0 {
		sel = len(fl.options) - 1
	}
	for i, o := range fl.options {
		if o.off != "" || o.agent.Harness != was.Harness {
			continue
		}
		if o.agent.Model == was.Model || was.Model == "" && harness.IsCheaper(harness.Name(o.agent.Harness), o.agent.Model) {
			sel = i
		}
	}
	return sel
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
		return f.sharing() && len(fl.options) > 1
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
			f.fields[f.focus].touched = true
			f.focus = i
			return
		}
	}
}

func (f *form) Init() tea.Cmd {
	if f.get("mode") == nil {
		return nil
	}
	return tea.Batch(f.begin(checkRepo), f.begin(checkLogins), f.begin(checkServer))
}

func (f *form) step(fl *field, d int) {
	for s := fl.sel + d; s >= 0 && s < len(fl.options); s += d {
		if fl.options[s].off == "" {
			fl.sel, fl.touched = s, true
			return
		}
	}
}

func (f *form) submit() (tea.Model, tea.Cmd) {
	if f.joining() {
		pin := f.get("pin")
		code, err := ParsePIN(pin.text.value())
		if err != "" {
			pin.err = err
			f.focus = f.indexOfKey("pin")
			return f, nil
		}
		pin.text.set(code)
	}
	if m := f.get(QMirror); m != nil && f.visible(m) && durability.BackupAddressHasLogin(m.text.value()) {
		m.err = "leave out the login and set GITHUB_TOKEN instead"
		f.focus = f.indexOfKey(QMirror)
		return f, nil
	}
	return f, f.start()
}

func (f *form) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		f.width, f.height = m.Width, m.Height
	case tea.MouseMsg:
		return f.click(m)
	case tea.KeyMsg:
		return f.key(m)
	case repoChecked, loginsChecked, serverChecked:
		return f, f.learn(msg)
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
	f.fields[f.focus].touched = true
	f.focus = h.field
	fl := f.fields[h.field]
	if fl.kind == kindButton {
		return f.submit()
	}
	f.starting, f.stopped = false, ""
	if h.option >= 0 && m.X >= h.from && fl.options[h.option].off == "" {
		fl.sel, fl.touched = h.option, true
	}
	return f, nil
}

func (f *form) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	fl := f.fields[f.focus]
	if k.Type != tea.KeyEnter {
		f.starting, f.stopped = false, ""
	}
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
		} else if fl.kind != kindText || !fl.text.upDown(-1) {
			f.move(-1)
		}
	case tea.KeyDown:
		if fl.kind == kindChoice {
			f.step(fl, 1)
		} else if fl.kind != kindText || !fl.text.upDown(1) {
			f.move(1)
		}
	case tea.KeyEnter:
		if fl.kind == kindButton || (fl.key == "pin" && f.joining()) {
			return f.submit()
		}
		f.move(1)
	default:
		if fl.kind == kindText {
			fl.text.press(k)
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

func (f *form) column() int {
	if f.columns() < narrowWidth {
		return stackColumn
	}
	return valueColumn
}

// textRoom leaves a column for the cursor after the last letter.
func (f *form) textRoom() int {
	return max(f.columns()-f.column()-1, 1)
}

func wrap(s string, width int) []string {
	return strings.Split(ansi.Wrap(s, max(width, 1), ""), "\n")
}

func (f *form) View() string {
	const withoutWordmark = 3
	for _, fl := range f.fields {
		if fl.kind == kindText {
			fl.text.width = f.textRoom()
		}
	}
	body := f.drawBody(math.MaxInt)
	if over := len(body.lines) + withoutWordmark - f.height; f.height > 0 && over > 0 {
		if p := f.get(QBrief); p != nil && f.visible(p) {
			body = f.drawBody(max(1, len(p.text.rows())-over))
		}
	}

	var c canvas
	c.text("")
	if f.fitsWithWordmark(len(body.lines)) {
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

func (f *form) drawBody(textRows int) canvas {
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
			f.drawField(&body, i, textRows)
		}
	}
	keys := wrap("↑/↓ choose · enter next · esc to quit", f.columns()-2)
	f.drawStatus(&body)
	if f.fitsWithWordmark(len(body.lines) + 1 + len(keys)) {
		body.text("")
	}
	for _, l := range keys {
		body.text("  " + formDim.Render(l))
	}
	return body
}

func (f *form) fitsWithWordmark(body int) bool {
	return f.height == 0 || body+len(wordmark)+2 <= f.height
}

// drawStatus keeps to the button's line when it can, so that the screen doesn't move.
func (f *form) drawStatus(c *canvas) {
	waiting, trouble := f.status()
	button := len(c.lines) - 1
	if beside := "   " + waiting; waiting != "" && lipgloss.Width(c.lines[button]+beside) <= f.columns() {
		c.lines[button] += formDim.Render(beside)
		waiting = ""
	}
	for _, l := range wrap(waiting, f.columns()-2) {
		if l != "" {
			c.text("  " + formDim.Render(l))
		}
	}
	for _, l := range wrap(trouble, f.columns()-2) {
		if l != "" {
			c.text("  " + formError.Render(l))
		}
	}
}

func (f *form) drawMode(c *canvas, i int) {
	fl := f.fields[i]
	for j, o := range fl.options {
		if o.off != "" {
			o.label += "   " + o.off
		}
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

// drawField shows at most textRows lines of a text, the ones around its cursor.
func (f *form) drawField(c *canvas, i, textRows int) {
	fl, focused := f.fields[i], i == f.focus
	type row struct {
		bullet, text string
		option       int
	}
	col := f.column()
	room := f.columns() - col
	var rows []row
	add := func(text string, style func(...string) string, option int) {
		for _, l := range wrap(text, room) {
			rows = append(rows, row{bullet: "  ", text: style(l), option: option})
		}
	}
	plain := func(s ...string) string { return strings.Join(s, " ") }

	switch {
	case fl.kind == kindText && fl.text.value() != "":
		lines, cursorRow := fl.text.draw()
		if !focused {
			lines = fl.text.rows()
		}
		shown := min(len(lines), textRows)
		fl.top = min(max(fl.top, cursorRow-shown+1), cursorRow, len(lines)-shown)
		for _, l := range lines[fl.top : fl.top+shown] {
			rows = append(rows, row{bullet: "  ", text: l, option: -1})
		}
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
				if j == fl.sel {
					rows[at].bullet = formAccent.Render("● ")
				}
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
		add(fl.chosen(), plain, -1)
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

func (fl *field) chosen() string {
	o := fl.options[fl.sel]
	if o.off != "" {
		return o.label + "   " + o.off
	}
	return o.label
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
		var value string
		if fl.kind == kindChoice {
			value = fl.options[fl.sel].label
		} else {
			value = fl.text.value()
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
		return Plan{JoinPIN: f.get("pin").text.value()}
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
		if b := f.get(shareBranch); f.visible(b) {
			p.ShareBranch = b.options[b.sel].value
		}
		return p
	}
	if b := f.get(QBrief); b != nil {
		p.Brief = strings.TrimSpace(b.text.value())
	}
	if m := f.get(QMirror); m != nil {
		p.MirrorURL = strings.TrimSpace(m.text.value())
	}
	return p
}
