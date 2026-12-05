package service

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// watchRow is a watched table row for the object ns/name at version rv.
func watchRow(ns, name, rv string, cells ...interface{}) metav1.TableRow {
	return metav1.TableRow{Cells: cells, Object: runtime.RawExtension{Raw: []byte(
		`{"kind":"PartialObjectMetadata","apiVersion":"meta.k8s.io/v1","metadata":{"namespace":"` + ns + `","name":"` + name + `","resourceVersion":"` + rv + `"}}`)}}
}

// streamEvents answers a watch with events, one JSON object per line as the API server sends them.
func streamEvents(events ...interface{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		for _, ev := range events {
			_ = enc.Encode(ev)
			w.(http.Flusher).Flush()
		}
	}
}

// tableEvent is a watch event carrying a table of rows; defs, if set, repeat the column definitions.
func tableEvent(typ string, defs []metav1.TableColumnDefinition, rows ...metav1.TableRow) map[string]interface{} {
	return map[string]interface{}{"type": typ, "object": metav1.Table{
		TypeMeta:          metav1.TypeMeta{Kind: "Table", APIVersion: "meta.k8s.io/v1"},
		ColumnDefinitions: defs,
		Rows:              rows,
	}}
}

func TestWatchTable(t *testing.T) {

	svc, api := newTestSvc(t)

	// A listing showing columns 0 and 2 (column 1 is -o wide only).
	from := &TableData{Headers: []string{"NAME", "AGE"}, ResourceVersion: "100", columns: []int{0, 2}}

	api.handle("/api/v1/namespaces/web/pods", streamEvents(
		tableEvent("ADDED", nil, metav1.TableRow{Cells: []interface{}{"api-1", "10.0.0.1", "1s"}, Object: runtime.RawExtension{Raw: []byte(
			`{"kind":"PartialObjectMetadata","apiVersion":"meta.k8s.io/v1","metadata":{"namespace":"web","name":"api-1","resourceVersion":"101","creationTimestamp":"2026-12-06T09:00:00Z"}}`)}}),
		tableEvent("MODIFIED", nil, watchRow("web", "api-0", "102", "api-0", "10.0.0.2", "5d")),
		map[string]interface{}{"type": "BOOKMARK", "object": map[string]interface{}{}}, // ignored
		// Column definitions on an event replace the remembered ones.
		tableEvent("DELETED", []metav1.TableColumnDefinition{{Name: "Name"}, {Name: "Age"}, {Name: "IP", Priority: 1}},
			watchRow("web", "api-0", "103", "api-0", "5d", "10.0.0.2")),
	))

	var got []TableEvent
	err := svc.WatchTable(context.Background(), "", "v1", "pods", "web", "spec.nodeName=n1", "app=api", from, func(ev TableEvent) {
		got = append(got, ev)
	})
	if err != nil {
		t.Fatalf("WatchTable() error = %v (the server closing the watch isn't an error)", err)
	}

	want := []TableEvent{
		{Type: "ADDED", Row: TableRowData{Namespace: "web", Name: "api-1", Cells: []string{"api-1", "1s"}, Created: time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC).Local()}, ResourceVersion: "101"},
		{Type: "MODIFIED", Row: TableRowData{Namespace: "web", Name: "api-0", Cells: []string{"api-0", "5d"}}, ResourceVersion: "102"},
		{Type: "DELETED", Row: TableRowData{Namespace: "web", Name: "api-0", Cells: []string{"api-0", "5d"}}, ResourceVersion: "103"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events =\n%+v\nwant\n%+v", got, want)
	}

	// A watch of the same listing, from its version, in table form.
	req := api.lastRequest("/api/v1/namespaces/web/pods")
	q := req.URL.Query()
	if q.Get("watch") != "true" || q.Get("resourceVersion") != "100" ||
		q.Get("fieldSelector") != "spec.nodeName=n1" || q.Get("labelSelector") != "app=api" {
		t.Errorf("query = %v, want a watch from version 100 with the selectors", q)
	}
	if accept := req.Header.Get("Accept"); accept != tableAccept {
		t.Errorf("Accept = %q, want the Table media type", accept)
	}
}

func TestWatchTableErrors(t *testing.T) {

	svc, api := newTestSvc(t)
	from := &TableData{ResourceVersion: "1", columns: []int{0}}
	watch := func(resource string) error {
		return svc.WatchTable(context.Background(), "", "v1", resource, "", "", "", from, func(TableEvent) {})
	}

	// The version is too old: the server says so in an ERROR event.
	api.handle("/api/v1/pods", streamEvents(map[string]interface{}{"type": "ERROR", "object": metav1.Status{
		Status: metav1.StatusFailure, Code: http.StatusGone, Reason: metav1.StatusReasonExpired, Message: "too old resource version: 1 (50)",
	}}))
	if err := watch("pods"); !apierrors.IsResourceExpired(err) {
		t.Errorf("expired version: error = %v, want IsResourceExpired", err)
	}

	// Watching isn't allowed: the request itself is refused.
	api.handle("/api/v1/secrets", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"kind":"Status","apiVersion":"v1","status":"Failure","reason":"Forbidden","code":403,"message":"cannot watch secrets"}`))
	}))
	err := watch("secrets")
	mustContain(t, err, "failed to watch secrets")
	if !apierrors.IsForbidden(err) {
		t.Errorf("IsForbidden(%v) = false", err)
	}

	// Garbage in the stream, and an ERROR event that isn't a Status.
	api.handle("/api/v1/nodes", "{not json")
	mustContain(t, watch("nodes"), "watch of nodes broke off")
	api.handle("/api/v1/services", streamEvents(map[string]interface{}{"type": "ADDED", "object": "not a table"}))
	mustContain(t, watch("services"), "failed to decode a services change")
	api.handle("/api/v1/configmaps", streamEvents(map[string]interface{}{"type": "ERROR", "object": "boom"}))
	mustContain(t, watch("configmaps"), "watch of configmaps failed")
}

func TestWatchTableStopsWithTheContext(t *testing.T) {

	svc, api := newTestSvc(t)

	// A server that keeps the watch open without sending anything.
	api.handle("/api/v1/pods", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- svc.WatchTable(ctx, "", "v1", "pods", "", "", "", &TableData{}, func(TableEvent) {})
	}()

	time.Sleep(100 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("WatchTable() after cancel = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("WatchTable() didn't return after its context was cancelled")
	}

	// Cancelled before it even connects: also not an error.
	if err := svc.WatchTable(ctx, "", "v1", "pods", "", "", "", &TableData{}, func(TableEvent) {}); err != nil {
		t.Errorf("WatchTable() with a cancelled context = %v, want nil", err)
	}
}

func TestClientRateLimits(t *testing.T) {

	svc, _ := newTestSvc(t)
	if svc.restCfg.QPS != 50 || svc.restCfg.Burst != 300 {
		t.Errorf("QPS/burst = %v/%v, want kubectl's 50/300 so screens opening ~20 watches aren't throttled", svc.restCfg.QPS, svc.restCfg.Burst)
	}
}
