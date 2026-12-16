//go:build !amd64

package search

func dotInt8(a, b []int8) int32 { return dotPlain(a, b) }
