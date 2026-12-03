// Package openfeature evaluates feature flags through OpenFeature, the
// vendor-neutral flag API, so the flag service (flagd, LaunchDarkly,
// Unleash, GO Feature Flag, ...) is a provider choice rather than code:
//
//	flags, err := openfeature.New(ctx, flagd.NewProvider(), cfg.Flags)
//	mw = append(mw, flags.Middleware()) // after authn
//	...
//	on, _ := flags.Client().BooleanValue(ctx, "new-checkout", false, of.EvaluationContext{})
//
// The middleware puts the verified caller (weft/authn) and the operation
// into each request's evaluation context, so targeting rules can roll a
// flag out per user without handlers passing anything. Register flags
// with the App (it is a weft.Server) so the provider shuts down with it.
package openfeature

import (
	"context"
	"fmt"
	"sync"
	"time"

	of "github.com/open-feature/go-sdk/openfeature"

	"github.com/ritwikmitra/go-weft"
	"github.com/ritwikmitra/go-weft/authn"
	"github.com/ritwikmitra/go-weft/transport"
)

// AttributeOperation is the evaluation context attribute holding the
// request's operation ("/pkg.Service/Method").
const AttributeOperation = "operation"

// Config configures the flag client; it is meant for a `flags:` section
// of service.yaml.
type Config struct {
	Domain      string        `yaml:"domain" doc:"OpenFeature domain the provider is bound to; empty binds it as the default provider."`
	InitTimeout time.Duration `yaml:"init_timeout" default:"10s" doc:"Time allowed for the provider to become ready at startup."`
}

// Flags is the flag client of one provider. It implements weft.Server.
type Flags struct {
	client *of.Client
	done   chan struct{}
	stop   sync.Once
}

// New binds provider to cfg.Domain and waits until it is ready, failing
// with WEFT2601 when it is not within init_timeout: a service that starts
// without its flags would serve every default value.
func New(ctx context.Context, provider of.FeatureProvider, cfg Config) (*Flags, error) {
	ctx, cancel := context.WithTimeout(ctx, cfg.InitTimeout)
	defer cancel()
	var err error
	if cfg.Domain == "" {
		err = of.SetProviderWithContextAndWait(ctx, provider)
	} else {
		err = of.SetNamedProviderWithContextAndWait(ctx, cfg.Domain, provider)
	}
	if err != nil {
		return nil, fmt.Errorf("weft/flags: provider %s not ready: %w (WEFT2601)", provider.Metadata().Name, err)
	}
	return &Flags{client: of.NewClient(cfg.Domain), done: make(chan struct{})}, nil
}

// Client returns the OpenFeature client to evaluate flags with. Pass the
// request's ctx so the middleware's evaluation context applies.
func (f *Flags) Client() *of.Client { return f.client }

// Middleware adds the caller and the operation to the evaluation context
// of each request: the authn subject as targeting key, every claim of the
// caller's credential as attributes, and AttributeOperation.
func (f *Flags) Middleware() weft.Middleware {
	return func(next weft.Handler) weft.Handler {
		return func(ctx context.Context, req any) (any, error) {
			return next(of.MergeTransactionContext(ctx, evaluationContext(ctx)), req)
		}
	}
}

// evaluationContext describes the request in ctx for targeting rules.
func evaluationContext(ctx context.Context) of.EvaluationContext {
	attrs := map[string]any{}
	if tr, ok := transport.FromServerContext(ctx); ok {
		attrs[AttributeOperation] = tr.Operation()
	}
	p, ok := authn.FromContext(ctx)
	if !ok {
		return of.NewTargetlessEvaluationContext(attrs)
	}
	for k, v := range p.Claims {
		attrs[k] = v
	}
	return of.NewEvaluationContext(p.Subject, attrs)
}

// Start waits until Stop, so Flags can be one of the App's servers.
func (f *Flags) Start(ctx context.Context) error {
	select {
	case <-ctx.Done():
	case <-f.done:
	}
	return nil
}

// Stop shuts down every OpenFeature provider of the process, letting
// them flush evaluation events. Calls after the first do nothing.
func (f *Flags) Stop(ctx context.Context) error {
	var err error
	f.stop.Do(func() {
		close(f.done)
		err = of.ShutdownWithContext(ctx)
	})
	return err
}
