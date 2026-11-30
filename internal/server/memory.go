package server

import (
	"net/http"

	"github.com/scolastico-dev/one-man-office/internal/api"
	"github.com/scolastico-dev/one-man-office/internal/board"
)

// registerMemory registers the routes of omo's memory store. Every one is
// refused by the board while memory.mode is not omo.
func (s *Server) registerMemory(mux *http.ServeMux) {
	s.registerRoutes(mux, []apiRoute{
		{"GET /api/memories", s.listMemories, agentRead},
		{"POST /api/memories", s.saveMemory, agentWrite},
		{"GET /api/memories/{id}", s.showMemory, agentRead},
		{"DELETE /api/memories/{id}", s.removeMemory, agentWrite},
	})
}

func (s *Server) listMemories(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	memories, err := s.board.Memories(r.Context(), actorFrom(r), board.MemoryFilter{Project: q.Get("project"), Search: q.Get("q")})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, api.MemoryList{Memories: memories})
}

func (s *Server) saveMemory(w http.ResponseWriter, r *http.Request) {
	var req api.CreateMemory
	if err := decode(w, r, &req); err != nil {
		writeError(w, r, err)
		return
	}
	m, err := s.board.SaveMemory(r.Context(), actorFrom(r), req)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) showMemory(w http.ResponseWriter, r *http.Request) {
	m, err := s.board.Memory(r.Context(), actorFrom(r), r.PathValue("id"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) removeMemory(w http.ResponseWriter, r *http.Request) {
	if _, err := s.board.RemoveMemory(r.Context(), actorFrom(r), r.PathValue("id")); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
