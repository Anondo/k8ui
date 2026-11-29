package service

import (
	"context"
	"fmt"
	"sort"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// KeyData is a Secret's or ConfigMap's key/value data, sorted by key.
type KeyData struct {
	Type    string
	Entries []KeyDataEntry
}

// KeyDataEntry is one key with its value.
type KeyDataEntry struct {
	Key   string
	Value []byte
}

// Secret fetches a secret's data; client-go already base64-decodes it.
func (ks *K8sSvc) Secret(ctx context.Context, namespace, name string) (*KeyData, error) {

	s, err := ks.clientSet.CoreV1().Secrets(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get secret: %v", err)
	}

	kd := &KeyData{Type: string(s.Type)}
	for _, k := range sortedKeys(s.Data) {
		kd.Entries = append(kd.Entries, KeyDataEntry{Key: k, Value: s.Data[k]})
	}

	return kd, nil
}

// ConfigMap fetches a configmap's data and binaryData together.
func (ks *K8sSvc) ConfigMap(ctx context.Context, namespace, name string) (*KeyData, error) {

	cm, err := ks.clientSet.CoreV1().ConfigMaps(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get configmap: %v", err)
	}

	// Keys are unique across data and binaryData (the API server enforces it).
	all := make(map[string][]byte, len(cm.Data)+len(cm.BinaryData))
	for k, v := range cm.Data {
		all[k] = []byte(v)
	}
	for k, v := range cm.BinaryData {
		all[k] = v
	}

	kd := &KeyData{}
	for _, k := range sortedKeys(all) {
		kd.Entries = append(kd.Entries, KeyDataEntry{Key: k, Value: all[k]})
	}

	return kd, nil
}

// sortedKeys returns m's keys in order.
func sortedKeys(m map[string][]byte) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
