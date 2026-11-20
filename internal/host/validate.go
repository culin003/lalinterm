package host

import (
	"fmt"
	"strings"
	"unicode"
)

func normalizeHost(h Host) (Host, error) {
	h.ID = strings.TrimSpace(h.ID)
	h.Name = strings.TrimSpace(h.Name)
	h.Addr = strings.TrimSpace(h.Addr)
	h.User = strings.TrimSpace(h.User)
	h.AuthID = strings.TrimSpace(h.AuthID)
	h.Group = strings.TrimSpace(h.Group)
	h.Color = strings.TrimSpace(h.Color)
	h.StartDir = strings.TrimSpace(h.StartDir)

	if h.Port == 0 {
		h.Port = DefaultPort
	}
	if h.HostKeyPolicy == "" {
		h.HostKeyPolicy = HostKeyTOFU
	}
	if h.KeepAlive == 0 {
		h.KeepAlive = DefaultKeepAlive
	}
	if h.DialTimeout == 0 {
		h.DialTimeout = DefaultDialTimeout
	}

	if err := validateHost(h); err != nil {
		return Host{}, err
	}

	jumps, err := normalizeUnique("jump id", h.JumpIDs, maxJumpDepth, maxIDLen, false)
	if err != nil {
		return Host{}, err
	}
	for _, jump := range jumps {
		if jump == h.ID {
			return Host{}, invalidf("jump ids must not contain the host itself")
		}
	}

	tags, err := normalizeUnique("tag", h.Tags, maxTags, maxTagLen, true)
	if err != nil {
		return Host{}, err
	}

	algos, err := normalizeUnique("algorithm override", h.AlgoOverrides, maxAlgoRules, maxAlgoLen, false)
	if err != nil {
		return Host{}, err
	}

	h.JumpIDs = jumps
	h.Tags = tags
	h.AlgoOverrides = algos

	return h, nil
}

func validateHost(h Host) error {
	if h.ID == "" {
		return invalidf("id is required")
	}
	if err := validateToken("id", h.ID, maxIDLen); err != nil {
		return err
	}
	if h.Name == "" {
		return invalidf("name is required")
	}
	if err := validateText("name", h.Name, maxNameLen); err != nil {
		return err
	}
	if h.Addr == "" {
		return invalidf("address is required")
	}
	if err := validateToken("address", h.Addr, maxAddrLen); err != nil {
		return err
	}
	if h.Port < 1 || h.Port > 65535 {
		return invalidf("port %d is out of range", h.Port)
	}
	if h.User != "" {
		if err := validateToken("user", h.User, maxUserLen); err != nil {
			return err
		}
	}
	if h.AuthID != "" {
		if err := validateToken("auth id", h.AuthID, maxIDLen); err != nil {
			return err
		}
	}
	if err := validateText("group", h.Group, maxGroupLen); err != nil {
		return err
	}
	if err := validateText("color", h.Color, maxColorLen); err != nil {
		return err
	}
	if err := validateText("start directory", h.StartDir, maxStartDirLen); err != nil {
		return err
	}
	if h.KeepAlive < 0 || h.KeepAlive > maxKeepAlive {
		return invalidf("keep alive %s is out of range", h.KeepAlive)
	}
	if h.DialTimeout <= 0 || h.DialTimeout > maxDialTimeout {
		return invalidf("dial timeout %s is out of range", h.DialTimeout)
	}
	if h.HostKeyPolicy != HostKeyStrict && h.HostKeyPolicy != HostKeyTOFU {
		return invalidf("unknown host key policy %q", h.HostKeyPolicy)
	}

	return nil
}

func validateText(field, value string, max int) error {
	if value == "" {
		return nil
	}
	if len(value) > max {
		return invalidf("%s is longer than %d bytes", field, max)
	}
	if hasControl(value) {
		return invalidf("%s contains control characters", field)
	}
	return nil
}

func validateToken(field, value string, max int) error {
	if err := validateText(field, value, max); err != nil {
		return err
	}
	for _, r := range value {
		if unicode.IsSpace(r) {
			return invalidf("%s must not contain whitespace", field)
		}
	}
	return nil
}

func hasControl(value string) bool {
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func normalizeUnique(field string, values []string, maxItems, maxLen int, fold bool) ([]string, error) {
	if len(values) > maxItems {
		return nil, invalidf("too many %ss: %d exceeds %d", field, len(values), maxItems)
	}
	if len(values) == 0 {
		return nil, nil
	}

	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			return nil, invalidf("%s must not be empty", field)
		}
		if len(value) > maxLen {
			return nil, invalidf("%s is longer than %d bytes", field, maxLen)
		}
		if hasControl(value) || strings.ContainsFunc(value, unicode.IsSpace) {
			return nil, invalidf("%s must not contain whitespace or control characters", field)
		}

		key := value
		if fold {
			key = strings.ToLower(value)
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, value)
	}

	return out, nil
}

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}
