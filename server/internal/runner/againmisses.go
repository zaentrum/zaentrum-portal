package runner

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Missing is a value a step names that comes from before and isn't there, in the
// run that is run again or in one inside it.
type Missing struct {
	Run        string `json:"run"`
	Automation string `json:"automation"`
	Step       string `json:"step"`
	Value      string `json:"value"`
}

// misses finds the values that the steps of the lines it goes on with name, of
// the items and branches that go on, of those that have not begun, and of its
// own. What a script reads isn't known.
type misses struct {
	ctx    context.Context
	st     *store.Store
	a      *RunAgain
	p      *past
	needs  *flow.Needs
	number int // the text read last, by its entry and part
	part   string
	text   string
	seen   map[Missing]bool
}

func (a *RunAgain) misses(ctx context.Context, st *store.Store, p *past, needs *flow.Needs, l *Line) error {
	a.Missing = []Missing{}
	m := &misses{ctx: ctx, st: st, a: a, p: p, needs: needs, seen: map[Missing]bool{}}
	return m.line(&around{l: l})
}

func (m *misses) add(n flow.Need) {
	is := Missing{Run: m.a.Old.ID, Automation: m.a.Old.Automation, Step: n.Step, Value: n.Name()}
	if !m.seen[is] {
		m.seen[is] = true
		m.a.Missing = append(m.a.Missing, is)
	}
}

// around is a line with those around it.
type around struct {
	l  *Line
	up *around
}

func (m *misses) branch(l *Line) string {
	name, _ := m.p.flow.branch(l.Frame, l.N)["name"].(string)
	return name
}

func (l *Line) goesOnAt() (step string, inside bool) {
	if l.Cur != nil {
		return l.Cur.Step, true
	}
	return l.Next, false
}

// knows is the entry of a step's answer in a line, or that one comes.
func (m *misses) knows(l *Line, id string) (entry int, comes bool) {
	if n := l.Answers[id]; n > 0 {
		return n, false
	}
	c := l.Cur
	if c == nil || c.Step == id {
		return 0, c != nil
	}
	if c.Frame == nil || m.p.flow.Kind(c.Step) != "parallel" {
		return 0, false
	}
	if n := c.Frame.Answers[id]; n > 0 {
		return n, false
	}
	for _, later := range c.Frame.Later {
		if entry, comes = m.knows(later, id); entry > 0 || comes {
			return entry, comes
		}
		at, inside := later.goesOnAt()
		if m.needs.Reaches(later.Frame, m.branch(later), at, inside, id) {
			return 0, true
		}
	}
	for n := c.Frame.Begun + 1; n <= c.Frame.Do; n++ {
		first, _ := m.p.flow.branch(c.Step, n)["first"].(string)
		name, _ := m.p.flow.branch(c.Step, n)["name"].(string)
		if m.needs.Reaches(c.Step, name, first, false, id) {
			return 0, true
		}
	}
	return 0, false
}

func (m *misses) read(number int, part string) (string, error) {
	if m.number != number || m.part != part {
		text, err := m.st.RunText(m.ctx, m.a.Old.ID, number, part)
		if err != nil {
			return "", err
		}
		m.number, m.part, m.text = number, part, text
	}
	return m.text, nil
}

func (m *misses) picks(number int, part string, path []string) (bool, error) {
	text, err := m.read(number, part)
	return err == nil && pick(text, path) != nil, err
}

// itemOf is the each whose item a value is, "" for the closest, and the path in
// it; ok is false where it is none.
func (m *misses) itemOf(n flow.Need) (each string, path []string, ok bool) {
	switch {
	case n.Head == "item":
		return "", n.Path, true
	case m.p.flow.Kind(n.Head) == "each" && len(n.Path) > 0 && n.Path[0] == "item":
		return n.Head, n.Path[1:], true
	}
	return "", nil, false
}

// there says that a value is there for a line, or comes.
func (m *misses) there(at *around, n flow.Need) (bool, error) {
	if each, path, ok := m.itemOf(n); ok {
		for x := at; x.up != nil; x = x.up {
			if frame := x.l.Frame; m.p.flow.Kind(frame) == "each" && (each == "" || each == frame) {
				return m.picks(x.up.l.Cur.Entry, partItem+strconv.Itoa(x.l.N), path)
			}
		}
		return true, nil
	}
	switch n.Head {
	case "setting":
		if len(n.Path) == 0 {
			return true, nil
		}
		if m.a.now {
			return m.a.settings[n.Path[0]] != nil, nil
		}
		return m.picks(1, partSettings, n.Path)
	case "start":
		return m.picks(1, partInput, n.Path)
	}
	for x := at; x != nil; x = x.up {
		if entry, comes := m.knows(x.l, n.Head); comes {
			return true, nil
		} else if entry > 0 {
			return m.picks(entry, partAnswer, n.Path)
		}
	}
	return false, nil
}

func (m *misses) of(at *around) []flow.Need {
	step, inside := at.l.goesOnAt()
	needs := m.needs.Line(at.l.Frame, m.branch(at.l), step, inside, func(id string) bool {
		entry, comes := m.knows(at.l, id)
		return entry > 0 || comes
	})
	// A long text is read once.
	slices.SortStableFunc(needs, func(x, y flow.Need) int { return strings.Compare(x.Head, y.Head) })
	return needs
}

func (m *misses) line(at *around) error {
	for _, n := range m.of(at) {
		ok := false
		if n.Outer || n.There {
			var err error
			if ok, err = m.there(at, n); err != nil {
				return err
			}
		}
		if !ok {
			m.add(n)
		}
	}
	c := at.l.Cur
	if c == nil || c.Frame == nil {
		return nil
	}
	for _, later := range c.Frame.Later {
		if err := m.line(&around{later, at}); err != nil {
			return err
		}
	}
	if m.p.flow.Kind(c.Step) == "each" {
		return m.items(at)
	}
	for n := c.Frame.Begun + 1; n <= c.Frame.Do; n++ {
		first, _ := m.p.flow.branch(c.Step, n)["first"].(string)
		if err := m.line(&around{&Line{Frame: c.Step, N: n, Next: first}, at}); err != nil {
			return err
		}
	}
	return nil
}

// items are those that have not begun: they all name the same, and what of it is
// of the item is looked up in each, in one read.
func (m *misses) items(at *around) error {
	c := at.l.Cur
	if c.Frame.Begun >= c.Frame.Do {
		return nil
	}
	first, _ := m.p.flow.steps[c.Step]["first"].(string)
	line := &around{&Line{Frame: c.Step, N: c.Frame.Begun + 1, Next: first}, at}
	own := []flow.Need{}
	for _, n := range m.of(line) {
		if each, _, ok := m.itemOf(n); ok && (each == "" || each == c.Step) {
			own = append(own, n)
			continue
		}
		ok := false
		if n.Outer || n.There {
			var err error
			if ok, err = m.there(line, n); err != nil {
				return err
			}
		}
		if !ok {
			m.add(n)
		}
	}
	if len(own) == 0 {
		return nil
	}
	parts := []string{}
	for n := c.Frame.Begun + 1; n <= c.Frame.Do; n++ {
		parts = append(parts, partItem+strconv.Itoa(n))
	}
	read := 0
	missing := map[int]bool{}
	err := m.st.EntryParts(m.ctx, m.a.Old.ID, c.Entry, parts, func(_, text string) {
		read++
		for i, n := range own {
			if _, path, _ := m.itemOf(n); !missing[i] && pick(text, path) == nil {
				missing[i] = true
			}
		}
	})
	if err == nil && read < len(parts) {
		err = store.ErrTextGone
	}
	for i, n := range own {
		if missing[i] {
			m.add(n)
		}
	}
	return err
}
