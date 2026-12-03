//go:build tools

// Pins golang.org/x/mobile so `gomobile bind ./mobile` works from this module.
package core

import _ "golang.org/x/mobile/bind"
