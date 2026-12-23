//go:build go1.27

package gateway

import (
	"context"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"net/http"
	"time"

	"github.com/sofmon/farcast/allthing/control"
	"github.com/sofmon/farcast/allthing/runtime"
)

// This file is what only the operator can ask. Its refusals may say more than
// an application's: they go to who may know.

var controlStatus = map[string]int{
	control.CodeNoModel:   http.StatusConflict,
	control.CodeOverLimit: http.StatusConflict,
	control.CodeExists:    http.StatusConflict,
	control.CodeDearer:    http.StatusConflict,
	control.CodeUnmetered: http.StatusServiceUnavailable,
	control.CodeNotFound:  http.StatusNotFound,
}

// tell answers the operator, with a document or with why not.
func tell(w http.ResponseWriter, body any, err error) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(operatorWithin))
	if refused, ok := errors.AsType[*runtime.Refused](err); ok {
		status, known := controlStatus[refused.Code]
		if !known {
			status = HTTPStatus(refused.Code)
		}
		w.Header().Set(HeaderCode, refused.Code)
		document(w, status, control.Error{Code: refused.Code, Text: refused.Text})
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	if body == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	document(w, http.StatusOK, body)
}

// document writes one of package control's. Both ends of it are encoding/json,
// so that an empty list is one thing on both.
func document(w http.ResponseWriter, status int, body any) {
	b, err := json.Marshal(body)
	if err != nil {
		fail(w, broken)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

// ask reads what the operator sent. It is as strict as with an application: a
// newer farcast that sends a field this gateway does not know meant something
// by it.
func ask(w http.ResponseWriter, r *http.Request, into any) error {
	raw, err := receive(w, r)
	if err != nil {
		return err
	}
	if jsonv2.Unmarshal(raw, into, jsonv2.RejectUnknownMembers(true)) != nil {
		return badRequest("the body is not something this gateway understands; it may be older than farcast")
	}
	return nil
}

func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), answerWithin)
	defer cancel()
	tell(w, s.Engine.State(ctx), nil)
}

func (s *Server) tasks(w http.ResponseWriter, r *http.Request) {
	t, err := s.Engine.Tasks(r.Context())
	tell(w, t, err)
}

func (s *Server) quote(w http.ResponseWriter, r *http.Request) {
	var t control.Task
	if err := ask(w, r, &t); err != nil {
		tell(w, nil, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), answerWithin)
	defer cancel()
	q, err := s.Engine.Quote(ctx, t)
	tell(w, q, err)
}

func (s *Server) addTask(w http.ResponseWriter, r *http.Request) {
	var add control.AddTask
	if err := ask(w, r, &add); err != nil {
		tell(w, nil, err)
		return
	}
	if add.Task.Name != r.PathValue("task") {
		tell(w, nil, badRequest("the task's name and its address do not agree"))
		return
	}
	ctx, cancel := quiet(r)
	defer cancel()
	q, err := s.Engine.AddTask(ctx, add)
	tell(w, q, err)
}

func (s *Server) removeTask(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := quiet(r)
	defer cancel()
	tell(w, nil, s.Engine.RemoveTask(ctx, r.PathValue("task")))
}

func (s *Server) answers(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), operatorWithin)
	defer cancel()
	a, err := s.Engine.Answers(ctx, r.PathValue("task"))
	tell(w, a, err)
}

func (s *Server) hold(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := quiet(r)
	defer cancel()
	tell(w, nil, s.Engine.Hold(ctx))
}

func (s *Server) release(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := quiet(r)
	defer cancel()
	tell(w, nil, s.Engine.Release(ctx))
}
