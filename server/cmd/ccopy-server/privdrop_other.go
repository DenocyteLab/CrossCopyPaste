//go:build !linux

package main

func dropPrivileges(string, func(string) string) error { return nil }

func becomeOwner(func(string) string) error { return nil }
