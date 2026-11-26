//go:build !p0test

package main

import "github.com/wailsapp/wails/v3/pkg/application"

func configureSmoke(_ *application.App, _ *application.WebviewWindow, _ *Bridge) {}
