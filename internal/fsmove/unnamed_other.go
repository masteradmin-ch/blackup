//go:build !linux

package fsmove

import "os"

func procPath(*os.File) string { return "" }

func unnamed(*os.Root, string, os.FileMode) (*os.File, error) { return nil, ErrNoUnnamed }

func name(*os.File, *os.Root, string) error { return ErrNoUnnamed }

func syncAll(*os.Root) error { return nil }
