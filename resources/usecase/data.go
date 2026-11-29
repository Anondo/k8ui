package usecase

import (
	"context"

	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/service"
)

// Data ...
type Data struct {
	k8sSvc service.K8sService
}

// NewData ...
func NewData(ksvc service.K8sService) domain.DataUsecase {
	return &Data{
		k8sSvc: ksvc,
	}
}

// Secret returns the secret's decoded entries.
func (d *Data) Secret(ctx context.Context, namespace, name string) (*domain.KeyData, error) {
	kd, err := d.k8sSvc.Secret(ctx, namespace, name)
	return toKeyData(kd, err)
}

// ConfigMap returns the configmap's entries (data and binaryData).
func (d *Data) ConfigMap(ctx context.Context, namespace, name string) (*domain.KeyData, error) {
	kd, err := d.k8sSvc.ConfigMap(ctx, namespace, name)
	return toKeyData(kd, err)
}

// toKeyData maps service key data to the domain type.
func toKeyData(kd *service.KeyData, err error) (*domain.KeyData, error) {

	if err != nil {
		return nil, err
	}

	out := &domain.KeyData{Type: kd.Type}
	for _, e := range kd.Entries {
		out.Entries = append(out.Entries, domain.DataEntry{Key: e.Key, Value: e.Value})
	}

	return out, nil
}
