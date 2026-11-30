package board

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/db"
)

// memoryRule says who may use omo's memory store.
const memoryRule = "the user and every agent may save, show, list and remove memories"

// Bounds of a memory: the title is one line, the body is text.
const (
	// MaxMemoryTitle is the longest memory title in characters.
	MaxMemoryTitle = 200
	// MaxMemoryBody is the longest memory body in bytes.
	MaxMemoryBody = 64 << 10
)

// checkMemoryMode refuses every memory operation while the memory module is
// not set to omo.
func (b *Board) checkMemoryMode() error {
	if b.env.Policy().Memory.Mode != api.MemoryModeOmo {
		return api.Errorf(api.CodeConflict, "the memory module is not set to omo, so omo keeps no memories; the user chooses this in the settings (memory.mode)")
	}
	return nil
}

func (b *Board) checkMemoryActor(a Actor) error {
	if err := checkActor(b.env.Policy(), a); err != nil {
		return err
	}
	if a.Role == api.RoleSystem {
		return api.Errorf(api.CodeForbidden, "omo itself keeps no memories: %s", memoryRule)
	}
	return b.checkMemoryMode()
}

// checkMemoryInput validates a new memory and returns it cleaned: the title
// trimmed, the projects without repeats and sorted.
func (b *Board) checkMemoryInput(req api.CreateMemory) (api.CreateMemory, error) {
	bad := func(format string, args ...any) (api.CreateMemory, error) {
		return req, api.Errorf(api.CodeValidation, format, args...)
	}
	if !utf8.ValidString(req.Title) || strings.ContainsFunc(req.Title, isTitleControl) {
		return bad("title must be one line without hidden or control characters")
	}
	req.Title = strings.TrimSpace(req.Title)
	if n := utf8.RuneCountInString(req.Title); n < 1 || n > MaxMemoryTitle {
		return bad("title must have 1 to %d characters", MaxMemoryTitle)
	}
	if !utf8.ValidString(req.Body) || strings.TrimSpace(req.Body) == "" {
		return bad("body must not be empty")
	}
	if len(req.Body) > MaxMemoryBody {
		return req, api.Errorf(api.CodeTooLarge, "a memory body has at most %d KiB; this one has %d KiB", MaxMemoryBody>>10, (len(req.Body)+1023)>>10)
	}
	switch {
	case req.Global && len(req.Projects) > 0:
		return bad("a memory is either global or for projects, not both")
	case !req.Global && len(req.Projects) == 0:
		return bad("a memory is either global or for at least one project: say which")
	}
	projects := []string{}
	for _, id := range req.Projects {
		if _, ok := b.env.Project(id); !ok {
			return bad("project %q does not exist", id)
		}
		if !slices.Contains(projects, id) {
			projects = append(projects, id)
		}
	}
	slices.Sort(projects)
	req.Projects = projects
	return req, nil
}

func memoryEvent(m api.Memory) api.MemoryEventData {
	return api.MemoryEventData{ID: m.ID, Title: m.Title, Global: m.Global, Projects: m.Projects}
}

const memorySelect = `SELECT id, title, body, author_role, author_name, author_ticket, created_at FROM memories`

func scanMemory(row interface{ Scan(...any) error }) (api.Memory, error) {
	var m api.Memory
	var created string
	if err := row.Scan(&m.ID, &m.Title, &m.Body, &m.SavedBy.Role, &m.SavedBy.Name, &m.SavedBy.Ticket, &created); err != nil {
		return m, err
	}
	var err error
	m.CreatedAt, err = parseTime(created)
	m.Projects = []string{}
	return m, err
}

func loadMemoryProjects(q db.Queryer, m *api.Memory) error {
	return each(q, `SELECT project_id FROM memory_projects WHERE memory_id = ? ORDER BY project_id`, m.ID, func(rows *sql.Rows) error {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		m.Projects = append(m.Projects, id)
		return nil
	})
}

func loadMemory(q db.Queryer, id string) (api.Memory, error) {
	m, err := scanMemory(q.QueryRow(memorySelect+` WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return m, api.Errorf(api.CodeNotFound, "memory %s does not exist", id)
	}
	if err != nil {
		return m, err
	}
	if err := loadMemoryProjects(q, &m); err != nil {
		return m, err
	}
	m.Global = len(m.Projects) == 0
	return m, nil
}

// checkMemoryLimits refuses a memory that would pass max_global or the
// max_per_project of any of its projects.
func checkMemoryLimits(q db.Queryer, limits api.MemorySettings, req api.CreateMemory) error {
	if req.Global {
		var n int
		if err := q.QueryRow(`SELECT COUNT(*) FROM memories m WHERE NOT EXISTS (SELECT 1 FROM memory_projects p WHERE p.memory_id = m.id)`).Scan(&n); err != nil {
			return err
		}
		if n >= limits.MaxGlobal {
			return api.Errorf(api.CodeConflict, "the limit of %d global memories is reached; remove a memory that is no longer needed first (omo ai memory remove ID), then save this one", limits.MaxGlobal)
		}
		return nil
	}
	for _, id := range req.Projects {
		var n int
		if err := q.QueryRow(`SELECT COUNT(*) FROM memory_projects WHERE project_id = ?`, id).Scan(&n); err != nil {
			return err
		}
		if n >= limits.MaxPerProject {
			return api.Errorf(api.CodeConflict, "the limit of %d memories for project %q is reached; remove a memory that is no longer needed first (omo ai memory remove ID), then save this one", limits.MaxPerProject, id)
		}
	}
	return nil
}

// SaveMemory stores a memory, saved by a, and emits memory.added. It is
// refused while the memory module is not set to omo, for an unknown project
// and while the limit of the global memories, or of any named project, is
// reached.
func (b *Board) SaveMemory(ctx context.Context, a Actor, req api.CreateMemory) (api.Memory, error) {
	if err := b.checkMemoryActor(a); err != nil {
		return api.Memory{}, err
	}
	req, err := b.checkMemoryInput(req)
	if err != nil {
		return api.Memory{}, err
	}
	var random [6]byte
	if _, err := rand.Read(random[:]); err != nil {
		return api.Memory{}, err
	}
	id := hex.EncodeToString(random[:])
	var out api.Memory
	err = b.write(ctx, func(tx *sql.Tx) error {
		if err := checkMemoryLimits(tx, b.env.Policy().Memory, req); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO memories (id, title, body, author_role, author_name, author_ticket, created_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, req.Title, req.Body, a.Role, a.Name, a.Ticket, b.stamp()); err != nil {
			return err
		}
		for _, p := range req.Projects {
			if _, err := tx.Exec(`INSERT INTO memory_projects (memory_id, project_id) VALUES (?, ?)`, id, p); err != nil {
				return err
			}
		}
		var err error
		if out, err = loadMemory(tx, id); err != nil {
			return err
		}
		return emit(tx, api.KindMemoryAdded, 0, a, memoryEvent(out))
	})
	return out, err
}

// Memory returns the memory id.
func (b *Board) Memory(ctx context.Context, a Actor, id string) (api.Memory, error) {
	if err := b.checkMemoryActor(a); err != nil {
		return api.Memory{}, err
	}
	var out api.Memory
	err := b.read(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = loadMemory(tx, id)
		return err
	})
	return out, err
}

// MemoryFilter narrows a list of memories. Project is a project id or
// api.MemoryGlobalFilter ("" for all); Search matches the title and the body,
// ignoring case.
type MemoryFilter struct {
	Project string
	Search  string
}

// Memories lists the memories matching f, newest first.
func (b *Board) Memories(ctx context.Context, a Actor, f MemoryFilter) ([]api.Memory, error) {
	if err := b.checkMemoryActor(a); err != nil {
		return nil, err
	}
	search := strings.ToLower(strings.TrimSpace(f.Search))
	out := []api.Memory{}
	err := b.read(ctx, func(tx *sql.Tx) error {
		var all []api.Memory
		rows, err := tx.Query(memorySelect + ` ORDER BY created_at DESC, id`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m, err := scanMemory(rows)
			if err != nil {
				return err
			}
			all = append(all, m)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
		for _, m := range all {
			if err := loadMemoryProjects(tx, &m); err != nil {
				return err
			}
			m.Global = len(m.Projects) == 0
			switch {
			case f.Project == api.MemoryGlobalFilter && !m.Global,
				f.Project != "" && f.Project != api.MemoryGlobalFilter && !slices.Contains(m.Projects, f.Project),
				search != "" && !strings.Contains(strings.ToLower(m.Title), search) && !strings.Contains(strings.ToLower(m.Body), search):
				continue
			}
			out = append(out, m)
		}
		return nil
	})
	return out, err
}

// RemoveMemory deletes the memory id and emits memory.removed.
func (b *Board) RemoveMemory(ctx context.Context, a Actor, id string) (api.Memory, error) {
	if err := b.checkMemoryActor(a); err != nil {
		return api.Memory{}, err
	}
	var out api.Memory
	err := b.write(ctx, func(tx *sql.Tx) error {
		m, err := loadMemory(tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM memory_projects WHERE memory_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM memories WHERE id = ?`, id); err != nil {
			return err
		}
		out = m
		return emit(tx, api.KindMemoryRemoved, 0, a, memoryEvent(m))
	})
	return out, err
}
