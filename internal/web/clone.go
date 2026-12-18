package web

import (
	"encoding/json"
	"io"
	"net/http"
	"qunguan/internal/core"
)

func (s *Server) cloneSettings(w http.ResponseWriter, r *http.Request) {
	if !miniRequest(r) {
		writeErr(w, coreDenied("请使用群管小程序"))
		return
	}
	actor, source, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var cmd core.CloneCommand
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(&cmd) != nil || dec.Decode(new(any)) != io.EOF {
		writeErr(w, coreBad("克隆请求无效"))
		return
	}
	view, err := s.svc.CloneSettings(r.Context(), actor.ID, source, cmd)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}
