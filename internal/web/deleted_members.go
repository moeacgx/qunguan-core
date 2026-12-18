package web

import (
	"encoding/json"
	"net/http"
)

func (s *Server) scanDeletedMembers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var in struct {
		Offset int `json:"offset"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); err != nil {
		writeErr(w, coreBad("分页参数无效"))
		return
	}
	page, err := s.svc.ScanDeletedMembers(r.Context(), u.ID, id, in.Offset)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) removeDeletedMember(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var in struct {
		Target int64  `json:"target"`
		Review string `json:"review"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); err != nil {
		writeErr(w, coreBad("确认参数无效"))
		return
	}
	if err := s.svc.RemoveDeletedMember(r.Context(), u.ID, id, in.Target, in.Review); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"removed": true})
}
