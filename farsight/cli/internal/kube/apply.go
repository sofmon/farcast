package kube

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
)

// Apply is one server-side apply of one document (§5.3). It returns the
// metadata of the object the server answered with.
//
// The request is
//
//	PATCH {base}{Kind.Path(ns,name)}?fieldManager=farcast&fieldValidation=Strict&force=<force>
//	Content-Type: application/apply-patch+yaml
//
// with the document's own bytes as its body, unchanged. A missing object is
// created. A 409
// whose causes are FieldManagerConflict is the server refusing to take fields
// another manager owns; FieldConflicts reads them. An apply is retried on 429
// and 503 (§3.4).
//
// The body is d.Raw, so Apply does not trust d's other fields to describe it:
// a Document built by hand, rather than by SplitStream, is held to the same
// checks. Its Kind must be a row of Kinds, and §5.2's checks run again on
// d.Raw alone (rawFault), which must be one document of d's kind, namespace
// and name, the Names of its kind's row included. So a ClusterRoleBinding of
// any other name, or a Secret whose bytes carry stringData, is refused here
// and nothing is sent, whoever built the Document, whatever its Kind.Names
// says.
//
// The one metadata.resourceVersion d.Raw may carry is the one
// AllowResourceVersion let SplitStream pass. The API server holds the apply
// to it: one that is no longer the stored one is a 409 that unwraps to
// tkube.ErrConflict, and nothing is written (§31, A31-2).
func (c *Client) Apply(ctx context.Context, d Document, force bool) (ObjectMeta, error) {
	if err := sendable(d); err != nil {
		return ObjectMeta{}, err
	}
	path := d.Kind.Path(d.Namespace, d.Name)
	q := writeQuery()
	q.Set("force", strconv.FormatBool(force))
	var answer struct {
		Metadata ObjectMeta `json:"metadata"`
	}
	err := c.decode(ctx, call{
		method:      http.MethodPatch,
		path:        path,
		query:       q,
		contentType: mediaApplyPatch,
		body:        d.Raw,
		retry:       true,
	}, &answer)
	if err != nil {
		return ObjectMeta{}, err
	}
	return answer.Metadata, nil
}

// sendable holds a document to every check, whoever built it.
func sendable(d Document) error {
	fault := kindFault(d.Kind)
	if fault == "" {
		fault = addressFault(d.Kind, d.Namespace, d.Name)
	}
	if fault == "" && len(d.Raw) == 0 {
		fault = "it has no bytes"
	}
	if fault == "" {
		fault = rawFault(d)
	}
	if fault != "" {
		return refuse(ErrRefusedDocument, "kube: document %d (%s %q) is refused: %s; nothing was sent", d.Index, d.Kind.Kind, d.Name, fault)
	}
	return nil
}

// CreateMissing makes the Secret or ConfigMap that d describes, with a POST of
// the document's own bytes, unless one of its name is there. That one stays as
// it is, which is no error: made is then false. It is for what must never be
// replaced, such as a key that others already know by its public half (ADR 0026
// P3). An apply cannot do that: without a resourceVersion it replaces, and an
// object that is not there has none.
//
// Only the reason AlreadyExists says that one is there. Any other 409 made
// nothing and is the error it is.
//
// It is sent again on 429 and 503, as an apply is. If the first one had gone
// through after all, made is false for an object that this call did make. The
// caller treats both alike: it cannot know whose the object is.
func (c *Client) CreateMissing(ctx context.Context, d Document) (made bool, err error) {
	if err := sendable(d); err != nil {
		return false, err
	}
	if d.Kind.Kind != kindSecret.Kind && d.Kind.Kind != kindConfigMap.Kind {
		return false, refuse(ErrRefusedDocument, "kube: %s %q is refused: only a Secret or a ConfigMap is created without an apply; nothing was sent", d.Kind.Kind, d.Name)
	}
	if d.allowedResourceVersion != "" {
		return false, refuse(ErrRefusedDocument, "kube: %s %q is refused: what is not there yet has no resourceVersion; nothing was sent", d.Kind.Kind, d.Name)
	}
	_, err = c.do(ctx, call{
		method:      http.MethodPost,
		path:        d.Kind.ListPath(d.Namespace),
		query:       writeQuery(),
		contentType: mediaYAML,
		body:        d.Raw,
		retry:       true,
	})
	if alreadyExists(err) {
		return false, nil
	}
	return err == nil, err
}

// alreadyExists reports a create that found one of that name.
func alreadyExists(err error) bool {
	var e *APIError
	return errors.As(err, &e) && e.KubernetesStatus && e.Status.Reason == "AlreadyExists"
}

// operationApply is the managed-fields operation of a server-side apply
// (meta/v1 ManagedFieldsOperationApply).
const operationApply = "Apply"

// IsOwnApply reports whether a managed-fields entry is farcast's own
// server-side apply of the object: FieldManager's Apply entry on the main
// resource (subresource ""). Every answer to Apply carries one. A write to
// /scale or /status is not an apply of the object, and no other manager's
// entry is farcast's, the kernel's included. cluster's DeploymentState reads
// it for an application's last apply.
func IsOwnApply(e ManagedFieldsEntry) bool {
	return isSSAEntry(FieldManager)(e)
}

func isSSAEntry(ssa string) func(ManagedFieldsEntry) bool {
	return func(e ManagedFieldsEntry) bool {
		return e.Manager == ssa && e.Operation == operationApply && e.Subresource == ""
	}
}

// deleteOptions is the body of DeleteSecret's request (meta/v1 DeleteOptions).
type deleteOptions struct {
	APIVersion    string        `json:"apiVersion"`
	Kind          string        `json:"kind"`
	Preconditions preconditions `json:"preconditions"`
}

type preconditions struct {
	UID string `json:"uid"`
}

// DeleteSecret deletes one Secret, preconditioned on its uid (§9.8). It is
// the only delete in the package.
//
// The uid is required: a delete without it could remove a Secret of the same
// name that another writer made since it was read. A uid that is no longer the
// stored one is a 409 that unwraps to tkube.ErrConflict, and an absent Secret
// a 404. It is never retried on 429 or 503.
func (c *Client) DeleteSecret(ctx context.Context, namespace, name, uid string) error {
	path, err := objectPath(kindSecret, namespace, name)
	if err != nil {
		return err
	}
	if uid == "" {
		return refuse(ErrRefusedDocument, "kube: the delete of Secret %s/%s names no uid, and farcast deletes only on its uid's precondition; nothing was sent", namespace, name)
	}
	body, err := json.Marshal(deleteOptions{APIVersion: "v1", Kind: "DeleteOptions", Preconditions: preconditions{UID: uid}})
	if err != nil {
		return err
	}
	_, err = c.do(ctx, call{
		method:      http.MethodDelete,
		path:        path,
		contentType: mediaJSON,
		body:        body,
	})
	return err
}
