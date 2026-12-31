package ppa

// Who can reach the PPA through the gateway. The gateway keeps the lists and enforces them: it is the
// only one that sees a visitor's address. They belong to the name, and it takes them from the owner
// of the module only, on the same proof as a registration.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/encedo/encedo-bridge/bridge"
)

// Access says which addresses reach the PPA's name. An empty Allow lets everyone in; an address in
// Deny is blocked even when Allow has it.
type Access struct {
	Allow, Deny []netip.Prefix
}

// accessMax is how many entries the gateway takes in one list.
const accessMax = 256

// ParseAddresses reads a list of IPv4 addresses and subnets. Empty entries are passed over and
// repeated ones taken once. The error names the entry by its place, from 1.
func ParseAddresses(entries []string) ([]netip.Prefix, error) {
	list := []netip.Prefix{}
	for i, e := range entries {
		e = strings.TrimSpace(e)
		if e == "" {
			continue
		}
		p, err := netip.ParsePrefix(e)
		if err != nil {
			var a netip.Addr
			if a, err = netip.ParseAddr(e); err == nil {
				p = netip.PrefixFrom(a, a.BitLen())
			}
		}
		if err != nil || !p.Addr().Is4() {
			return nil, &AddressError{i + 1, e}
		}
		if p = p.Masked(); !slices.Contains(list, p) {
			list = append(list, p)
		}
	}
	if len(list) > accessMax {
		return nil, fmt.Errorf("%d addresses, %d is the most", len(list), accessMax)
	}
	return list, nil
}

// AddressError: an entry of a list is not an address.
type AddressError struct {
	Entry int // its place in the list, from 1
	Text  string
}

func (e *AddressError) Error() string {
	return fmt.Sprintf("%q is not an IPv4 address or subnet", e.Text)
}

// Addresses writes a list the way a person does: one address without its /32.
func Addresses(list []netip.Prefix) []string {
	out := make([]string, len(list))
	for i, p := range list {
		if out[i] = p.String(); p.IsSingleIP() {
			out[i] = p.Addr().String()
		}
	}
	return out
}

// Equal: the same addresses, in any order.
func (a Access) Equal(b Access) bool {
	same := func(x, y []netip.Prefix) bool {
		return len(x) == len(y) && !slices.ContainsFunc(x, func(p netip.Prefix) bool { return !slices.Contains(y, p) })
	}
	return same(a.Allow, b.Allow) && same(a.Deny, b.Deny)
}

// GetAccess asks the gateway for the lists of the bridge's name. The configuration gets a copy, here
// and in SetAccess; the caller saves it.
func GetAccess(ctx context.Context, m Module, login Login, c *bridge.Config, post Post) (Access, error) {
	return access(ctx, m, login, c, post, map[string]any{"action": "get"})
}

// SetAccess replaces both lists, and returns them as the gateway keeps them. The attestation is bound
// to these very lists. Somebody else may change them too (the gateway's administrator): read them
// just before.
func SetAccess(ctx context.Context, m Module, login Login, c *bridge.Config, post Post, a Access) (Access, error) {
	texts := func(list []netip.Prefix) []string { // never nil: the gateway wants both lists
		out := make([]string, len(list))
		for i, p := range list {
			out[i] = p.String()
		}
		return out
	}
	return access(ctx, m, login, c, post, map[string]any{"action": "set", "allow": texts(a.Allow), "deny": texts(a.Deny)})
}

func access(ctx context.Context, m Module, login Login, c *bridge.Config, post Post, say map[string]any) (Access, error) {
	request, _, err := prove(ctx, m, login, c, post, "/bridge/acl/challenge", say, nil)
	if err != nil {
		return Access{}, accessError(err)
	}
	var reply struct {
		Name  string   `json:"name"`
		Allow []string `json:"allow"`
		Deny  []string `json:"deny"`
	}
	if err := ask(ctx, post, gatewayURL(c, "/bridge/acl"), request, &reply); err != nil {
		return Access{}, accessError(err)
	}
	allow, err1 := ParseAddresses(reply.Allow)
	deny, err2 := ParseAddresses(reply.Deny)
	// Not read as "everyone": a list that is not understood must not be shown, or saved again, as empty.
	if reply.Name != c.Name || reply.Allow == nil || reply.Deny == nil || err1 != nil || err2 != nil {
		return Access{}, errors.New("the gateway's answer is not for this bridge")
	}
	a := Access{Allow: allow, Deny: deny}
	c.Access = &bridge.Access{Allow: Addresses(allow), Deny: Addresses(deny), AsOf: time.Now().UTC().Truncate(time.Second)}
	return a, nil
}

// KnownAccess is what the gateway last said, from the configuration: no login and no request. ok is
// false when there is nothing, or nothing that can be read.
func KnownAccess(c *bridge.Config) (a Access, asOf time.Time, ok bool) {
	if c.Access == nil {
		return a, asOf, false
	}
	allow, err1 := ParseAddresses(c.Access.Allow)
	deny, err2 := ParseAddresses(c.Access.Deny)
	return Access{Allow: allow, Deny: deny}, c.Access.AsOf, err1 == nil && err2 == nil
}

// accessError puts the gateway's refusals that a person can do something about in words.
func accessError(err error) error {
	var refused *gatewayError
	if !errors.As(err, &refused) {
		return err
	}
	switch {
	case refused.status == http.StatusForbidden && strings.Contains(refused.reason, "no bridge registered"):
		return errors.New("the gateway does not know this bridge: register it again")
	case refused.status == http.StatusConflict:
		return errors.New("another PPA's bridge holds this name at the gateway")
	case refused.status == http.StatusTooManyRequests:
		return errors.New("too many requests to the gateway: try again in a minute")
	}
	return fmt.Errorf("the gateway refused: %w", refused)
}
