package service

import (
	"errors"
	"reflect"
	"testing"

	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/tools/remotecommand"
)

func TestSizeQueue(t *testing.T) {

	ch := make(chan TerminalSize, 2)
	ch <- TerminalSize{Width: 80, Height: 24}
	ch <- TerminalSize{Width: 120, Height: 40}
	close(ch)

	q := sizeQueue(ch)

	for _, want := range []remotecommand.TerminalSize{{Width: 80, Height: 24}, {Width: 120, Height: 40}} {
		if got := q.Next(); got == nil || *got != want {
			t.Errorf("Next() = %v, want %v", got, want)
		}
	}

	if got := q.Next(); got != nil {
		t.Errorf("Next() after close = %v, want nil", got)
	}
}

func TestRouteRuntimeErrors(t *testing.T) {

	saved := utilruntime.ErrorHandlers
	t.Cleanup(func() { utilruntime.ErrorHandlers = saved })

	type call struct {
		port int
		msg  string
	}
	var calls []call

	RouteRuntimeErrors(func(port int, err error) { calls = append(calls, call{port, err.Error()}) })

	utilruntime.HandleError(errors.New("an error occurred forwarding 8080 -> 80: connection refused"))
	utilruntime.HandleError(errors.New("some unrelated failure"))

	want := []call{{8080, "an error occurred forwarding 8080 -> 80: connection refused"}}
	if !reflect.DeepEqual(calls, want) {
		t.Errorf("routed calls = %+v, want %+v (unrelated errors dropped, not printed)", calls, want)
	}
}

func TestSortedKeys(t *testing.T) {

	got := sortedKeys(map[string][]byte{"b": nil, "a": nil, "c": nil})
	if want := []string{"a", "b", "c"}; !reflect.DeepEqual(got, want) {
		t.Errorf("sortedKeys() = %v, want %v", got, want)
	}

	if got := sortedKeys(nil); len(got) != 0 {
		t.Errorf("sortedKeys(nil) = %v, want empty", got)
	}
}
