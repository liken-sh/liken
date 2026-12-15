//go:build !likenprofile

// Package profile enables CPU and allocation profiles in lab builds.
package profile

func Start(dir string)    {}
func Label(domain string) {}
