package domain

import "context"

// KeyData is the key/value data of a Secret or ConfigMap, sorted by key.
type KeyData struct {
	Type    string // secret type, e.g. "Opaque"; empty for ConfigMaps
	Entries []DataEntry
}

// DataEntry is one key with its (decoded) value.
type DataEntry struct {
	Key   string
	Value []byte
}

// DataUsecase reads Secret and ConfigMap values.
type DataUsecase interface {
	Secret(ctx context.Context, namespace, name string) (*KeyData, error)
	ConfigMap(ctx context.Context, namespace, name string) (*KeyData, error)
}
