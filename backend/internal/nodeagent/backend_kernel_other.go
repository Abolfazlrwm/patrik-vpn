//go:build !linux

package nodeagent

import (
	"errors"

	"github.com/patrikvpn/patrik-vpn/networking/wgkeys"
)

// NewKernel is only available on Linux.
func NewKernel(string, wgkeys.Key, int) (Backend, error) {
	return nil, errors.New("kernel WireGuard backend requires Linux; use PATRIK_NODE_MODE=userspace for labs")
}
