//go:build js && wasm

package main

// В браузерном эмуляторе Telegram и репозиторий подставляет wasm_main.go.

func newMessenger(Config) Messenger { return &MemChat{} }
func newStore(Config) Store         { return &MemStore{Files: map[string]string{}} }
