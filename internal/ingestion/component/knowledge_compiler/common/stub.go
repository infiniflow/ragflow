//go:build !ee

package common

var additionalKindTaskTypes = map[string]string{}

func RequireCompilationFeature(_ string) error { return nil }
