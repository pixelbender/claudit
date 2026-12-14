package ui

// openPath shows t in the file view as a click in the explorer does, its row revealed in the
// explorer. The path is looked at again first: a file swapped for a link that leads out of the
// project since it was drawn is not opened, and a link that leads elsewhere inside it opens what
// it leads to now. A file that cannot be read any more says so in the chat.
func (m *Model) openPath(t pathTarget) {
	real, ok := pathReal(m.Sim.State().Root, t.path)
	if ok {
		m.Sim.Reveal(real)
		ok = m.viewFile(real)
	}
	if !ok {
		m.local("Error: open " + t.shown + ": it cannot be read")
	}
}
