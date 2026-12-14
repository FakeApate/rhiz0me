package probe

// A thin, parse-only guard on a desired port map before it is stored as intent or
// pushed. The node remains the real authority (it re-validates and can reject), but
// because intent is now persisted and re-applied even while the node is offline, we
// mirror the node's structural checks here so an obviously-bad edit fails fast in the
// UI instead of being saved and rejected on every reconcile.

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/fakeapate/rhiz0me/services/monitor/internal/model"
)

// Reserved onion port the node refuses to route from its config: the HTTP control
// plane. This mirrors the node's fixed MGMT_PORT=80 constant (see
// node/src/main.rs); the management value is also taken per-node from the
// record, so a non-default node is still covered.
const defaultMgmtPort = 80

// normalizePorts checks that every key is a port number that is not reserved and every
// value is a target the node accepts: a bare host:port, or http://host:port. It returns
// the map with each key in canonical decimal form ("08080" -> "8080"), the form the node
// reports back, so desired and observed config compare equal. reserved lists the ports
// that must not be routed. A failure wraps model.ErrInvalidConfig. It does not check
// reachability.
func normalizePorts(ports map[string]string, reserved ...int) (map[string]string, error) {
	out := make(map[string]string, len(ports))
	for port, target := range ports {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("%w: invalid onion port %q", model.ErrInvalidConfig, port)
		}
		if slices.Contains(reserved, n) {
			return nil, fmt.Errorf("%w: port %d is reserved", model.ErrInvalidConfig, n)
		}
		if err := validTarget(target); err != nil {
			return nil, fmt.Errorf("%w: target for port %d %v", model.ErrInvalidConfig, n, err)
		}
		key := strconv.Itoa(n)
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("%w: port %d is listed twice", model.ErrInvalidConfig, n)
		}
		out[key] = target
	}
	return out, nil
}

// validTarget mirrors the node's parse_target: an optional http:// prefix, no other
// scheme, then a non-empty host and a numeric port.
func validTarget(target string) error {
	hostport := strings.TrimPrefix(target, "http://")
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

// reservedPorts returns the ports a node will not route, for normalizePorts: its
// management port (from the record, defaulting to 80 on a legacy/zero value).
func reservedPorts(mgmtPort int) []int {
	if mgmtPort == 0 {
		mgmtPort = defaultMgmtPort
	}
	return []int{mgmtPort}
}
