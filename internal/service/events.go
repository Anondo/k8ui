package service

import (
	"encoding/json"
	"time"

	v1 "k8s.io/api/core/v1"
)

// EventData is what an event says, from the object a core events table row carries.
type EventData struct {
	Type, Reason, Message string
	Object                EventObject
	Count                 int32
	First, Last           time.Time // when it was first and last seen
	Source                string    // who reported it, e.g. "kubelet on node-1"
}

// EventObject is the object an event is about.
type EventObject struct {
	Kind, APIVersion, Namespace, Name string
	FieldPath                         string // the part of it, e.g. spec.containers{main}
}

// eventData reads an event row's object; nil if it isn't one.
func eventData(raw []byte) *EventData {

	var e v1.Event
	if err := json.Unmarshal(raw, &e); err != nil || e.Kind != "Event" {
		return nil
	}

	o := e.InvolvedObject
	d := &EventData{
		Type: e.Type, Reason: e.Reason, Message: e.Message,
		Object: EventObject{Kind: o.Kind, APIVersion: o.APIVersion, Namespace: o.Namespace, Name: o.Name, FieldPath: o.FieldPath},
		Count:  max(e.Count, 1),
	}

	// Newer reporters fill eventTime and series instead of the timestamps and count.
	d.First = firstTime(e.FirstTimestamp.Time, e.EventTime.Time, e.CreationTimestamp.Time)
	d.Last = firstTime(e.LastTimestamp.Time, e.EventTime.Time, d.First)
	if s := e.Series; s != nil {
		d.Count = max(s.Count, d.Count)
		d.Last = firstTime(s.LastObservedTime.Time, d.Last)
	}

	component, host := e.Source.Component, e.Source.Host
	if component == "" {
		component, host = e.ReportingController, e.ReportingInstance
	}
	d.Source = component
	if host != "" && host != component {
		d.Source += " on " + host
	}

	return d
}

// firstTime returns the first set time.
func firstTime(times ...time.Time) time.Time {
	for _, t := range times {
		if !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}
