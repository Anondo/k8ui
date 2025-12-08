package domain

import "context"

// Resource ...
type Resource struct {
	Name    string
	IsReady bool
	Roles   string
	Age     string
}

// ResourceUsecase ...
type ResourceUsecase interface {
	List(context.Context) ([]Resource, error)
	Describe(context.Context, string) (*string, error)
}
