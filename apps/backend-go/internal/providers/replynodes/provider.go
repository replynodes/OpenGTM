// Copyright (C) 2026 ReplyNodes. Part of OpenGTM, licensed under the GNU
// Affero General Public License v3.0 (see LICENSE and NOTICE).

package replynodes

import (
	"context"
	"errors"
	"net/http"

	"github.com/debpalash/OpenGTM/apps/backend-go/internal/providers"
)

// provider adapts one action to the providers.Provider contract.
type provider struct{ a action }

func (p provider) Name() string                 { return "replynodes_" + p.a.name }
func (provider) KeyEnv() []string               { return []string{EnvKey} }
func (provider) CacheByInput()                  {}
func (provider) CooldownClass() providers.Class { return providers.ClassUpstream }

// Capabilities lists the lead fields the provider can fill.
func (p provider) Capabilities() []string { return append([]string(nil), p.a.caps...) }

func (p provider) supports(field string) bool {
	if field == "" || field == p.Name() {
		return true
	}
	for _, c := range p.a.caps {
		if c == field {
			return true
		}
	}
	return false
}

func (p provider) Enrich(ctx context.Context, c *http.Client, key func() (string, error), in providers.Input) (providers.Output, error) {
	if !p.supports(in.Field) {
		return fail("Unsupported ReplyNodes target field"), nil
	}
	k, err := key()
	if err != nil {
		return providers.Output{}, err
	}
	if k == "" {
		return fail("No ReplyNodes API key configured"), nil
	}
	f, err := p.a.run(newCaller(ctx, c, k), in)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return providers.Output{}, cerr
		}
		var ae *apiError
		if errors.As(err, &ae) {
			return fail(providers.Scrub(ae.msg, k)), nil
		}
		// Transport failures from providers.Do are already scrubbed of the key.
		return fail(providers.TruncRunes(providers.Scrub(err.Error(), k), 200)), nil
	}
	if f == nil || f.Len() == 0 {
		return fail("No data from ReplyNodes"), nil
	}
	var val any
	if in.Field != "" {
		val, _ = f.Get(in.Field)
	}
	return providers.Output{Value: val, Confidence: p.a.conf, Extra: f}, nil
}

func init() {
	for _, a := range actions {
		providers.Register(provider{a: a})
	}
}

// Confidence returns the confidence a provider reports on success (0 when
// name is not a ReplyNodes provider).
func Confidence(name string) float64 {
	for _, a := range actions {
		if "replynodes_"+a.name == name {
			return a.conf
		}
	}
	return 0
}
