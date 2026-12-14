package main

import (
	"errors"
)

// errAuth — токен GitHub недействителен, истёк или отозван.
var errAuth = errors.New("токен GitHub недействителен или истёк")

var errNotFound = errors.New("not found")

type ghEntry struct {
	Name string `json:"name"`
	Type string `json:"type"` // file / dir
}

func stripNewlines(s string) string {
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\n' && s[i] != '\r' {
			b = append(b, s[i])
		}
	}
	return string(b)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
