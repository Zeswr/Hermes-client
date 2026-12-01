//go:build tools

// Package tools pins gomobile's bind package, which `gomobile bind` needs
// in the module (SagerNet's fork, as sing-box uses).
package tools

import _ "github.com/sagernet/gomobile"
