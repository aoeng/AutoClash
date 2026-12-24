//go:build tools

package mobile

// Keep the binding support packages in the module used by gomobile bind.
import _ "golang.org/x/mobile/bind"
