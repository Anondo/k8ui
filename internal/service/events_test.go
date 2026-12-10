package service

import (
	"context"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

func TestEventTablesCarryWhatEventsSay(t *testing.T) {

	svc, api := newTestSvc(t)

	event := `{"kind":"Event","apiVersion":"v1","metadata":{"namespace":"web","name":"web-0.1"},` +
		`"involvedObject":{"kind":"Pod","apiVersion":"v1","namespace":"web","name":"web-0","fieldPath":"spec.containers{main}"},` +
		`"reason":"BackOff","message":"Back-off restarting","type":"Warning","count":37,` +
		`"firstTimestamp":"2026-12-11T09:00:00Z","lastTimestamp":"2026-12-11T10:00:00Z","source":{"component":"kubelet","host":"node-1"}}`
	api.handle("/api/v1/namespaces/web/events", metav1.Table{
		TypeMeta:          metav1.TypeMeta{Kind: "Table", APIVersion: "meta.k8s.io/v1"},
		ColumnDefinitions: []metav1.TableColumnDefinition{{Name: "Last Seen"}},
		Rows:              []metav1.TableRow{{Cells: []interface{}{"5m"}, Object: runtime.RawExtension{Raw: []byte(event)}}},
	})

	got, err := svc.Table(context.Background(), "", "v1", "events", "web", "", "")
	if err != nil {
		t.Fatalf("Table() error = %v", err)
	}
	want := EventData{
		Type: "Warning", Reason: "BackOff", Message: "Back-off restarting", Count: 37,
		Object: EventObject{Kind: "Pod", APIVersion: "v1", Namespace: "web", Name: "web-0", FieldPath: "spec.containers{main}"},
		First:  time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC), Last: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC),
		Source: "kubelet on node-1",
	}
	if e := got.Rows[0].Event; e == nil || !e.First.Equal(want.First) || !e.Last.Equal(want.Last) {
		t.Fatalf("Event = %+v, want %+v", e, want)
	} else {
		e.First, e.Last = want.First, want.Last
		if *e != want {
			t.Errorf("Event = %+v, want %+v", *e, want)
		}
	}
	if q := api.lastRequest("/api/v1/namespaces/web/events").URL.Query().Get("includeObject"); q != "Object" {
		t.Errorf("events includeObject = %q, want Object", q)
	}
}

func TestEventDataFromNewerReporters(t *testing.T) {

	// events.k8s.io reporters set eventTime, series and the reporting controller instead.
	e := eventData([]byte(`{"kind":"Event","metadata":{"creationTimestamp":"2026-12-11T08:00:00Z"},` +
		`"eventTime":"2026-12-11T09:00:00.000000Z","series":{"count":5,"lastObservedTime":"2026-12-11T10:00:00.000000Z"},` +
		`"reportingComponent":"default-scheduler","reportingInstance":"default-scheduler-node-1","type":"Warning"}`))
	if e == nil {
		t.Fatal("no event")
	}
	if e.Count != 5 || e.First.UTC().Hour() != 9 || e.Last.UTC().Hour() != 10 || e.Source != "default-scheduler on default-scheduler-node-1" {
		t.Errorf("event = %+v", e)
	}

	// Only the creation time, and the same reporter twice.
	e = eventData([]byte(`{"kind":"Event","metadata":{"creationTimestamp":"2026-12-11T08:00:00Z"},"source":{"component":"x","host":"x"}}`))
	if e.Count != 1 || e.First.UTC().Hour() != 8 || !e.Last.Equal(e.First) || e.Source != "x" {
		t.Errorf("event = %+v", e)
	}

	for _, raw := range []string{`{"kind":"Pod"}`, `not json`} {
		if e := eventData([]byte(raw)); e != nil {
			t.Errorf("eventData(%s) = %+v, want nil", raw, e)
		}
	}
}
