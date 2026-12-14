package tui

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// validPort mirrors the Monitor's port rule: 1-65535, not the management port. It
// returns the canonical decimal form of key.
func validPort(key string, mgmt int) (string, error) {
	n, err := strconv.Atoi(key)
	if err != nil || n < 1 || n > 65535 {
		return "", fmt.Errorf("invalid onion port %q", key)
	}
	if n == mgmt {
		return "", fmt.Errorf("port %d is reserved", n)
	}
	return strconv.Itoa(n), nil
}

// validTarget mirrors the Monitor's target rule: host:port or http://host:port.
func validTarget(t string) error {
	hostport := strings.TrimPrefix(t, "http://")
	if strings.Contains(hostport, "://") {
		return errors.New("must be host:port or http://host:port")
	}
	host, port, err := net.SplitHostPort(hostport)
	if err != nil || host == "" {
		return errors.New("must be host:port or http://host:port")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 0 || n > 65535 {
		return errors.New("has an invalid port")
	}
	return nil
}

// validInventoryPath rejects an empty path or one already listed.
func validInventoryPath(p string, existing []string) error {
	p = strings.TrimSpace(p)
	if p == "" {
		return errors.New("path is empty")
	}
	for _, e := range existing {
		if e == p {
			return fmt.Errorf("%q is already listed", p)
		}
	}
	return nil
}
