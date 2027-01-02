package firstrun

import tea "github.com/charmbracelet/bubbletea"

func NewFormForTest(p Plan, asked map[string]bool, remembered Remembered) tea.Model {
	return newForm(p, asked, remembered)
}
