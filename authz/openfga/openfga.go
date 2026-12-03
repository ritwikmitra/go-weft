// Package openfga is an authz.Authorizer that asks an OpenFGA server
// (relationship-based access control, as in Google Zanzibar) about each
// request.
//
//	a, err := openfga.Connect(cfg.OpenFGA)
//	mw = append(mw, authz.Middleware(a, authz.HeaderSubject("x-user-id")))
//
// By default it checks whether user:<subject> has the can_call relation
// on operation:<pkg.Service/Method>; an anonymous request is checked as
// user:*, so a model can grant public operations to everyone. WithCheck
// asks about other objects, such as the document a request names.
package openfga

import (
	"context"
	"errors"
	"strings"
	"time"

	fga "github.com/openfga/go-sdk"
	"github.com/openfga/go-sdk/client"
	"github.com/openfga/go-sdk/credentials"

	"github.com/ritwikmitra/go-weft/authz"
)

// Config is the `openfga` section of service.yaml.
type Config struct {
	URL      string        `yaml:"url" default:"http://localhost:8080" doc:"OpenFGA HTTP API URL."`
	StoreID  string        `yaml:"store_id" default:"" doc:"Store to check against; required."`
	ModelID  string        `yaml:"model_id" default:"" doc:"Authorization model ID; empty uses the store's latest model. Pin it in production, so a model change is a deploy."`
	APIToken string        `yaml:"api_token" default:"" doc:"Pre-shared key, when the server requires one; prefer WEFT_OPENFGA_API_TOKEN from a secret."`
	Timeout  time.Duration `yaml:"timeout" default:"250ms" doc:"Time allowed for one check, retries included; a check that takes longer refuses the request (UNAVAILABLE)."`
}

// Authorizer asks OpenFGA about each request.
type Authorizer struct {
	c       *client.OpenFgaClient
	timeout time.Duration
	check   func(authz.Request) client.ClientCheckRequest
}

// Connect returns an Authorizer for cfg. It fails (WEFT2003) without a
// store ID or with an invalid URL. The SDK retries a check once when the
// server is overloaded; the caller's retry budget covers the rest.
func Connect(cfg Config) (*Authorizer, error) {
	if cfg.StoreID == "" {
		return nil, errors.New("openfga: store_id is required (WEFT2003)")
	}
	cc := &client.ClientConfiguration{
		ApiUrl: cfg.URL, StoreId: cfg.StoreID, AuthorizationModelId: cfg.ModelID,
		RetryParams: &fga.RetryParams{MaxRetry: 1, MinWaitInMs: 10},
	}
	if cfg.APIToken != "" {
		cc.Credentials = &credentials.Credentials{Method: credentials.CredentialsMethodApiToken, Config: &credentials.Config{ApiToken: cfg.APIToken}}
	}
	c, err := client.NewSdkClient(cc)
	if err != nil {
		return nil, errors.New("openfga: " + err.Error() + " (WEFT2003)")
	}
	a := New(c)
	a.timeout = cfg.Timeout
	return a, nil
}

// New returns an Authorizer on an existing client, with no timeout of its
// own.
func New(c *client.OpenFgaClient) *Authorizer { return &Authorizer{c: c, check: defaultCheck} }

// defaultCheck asks whether the subject can_call the operation.
func defaultCheck(r authz.Request) client.ClientCheckRequest {
	user := "user:*"
	if r.Subject != "" {
		user = "user:" + r.Subject
	}
	return client.ClientCheckRequest{User: user, Relation: "can_call", Object: "operation:" + strings.TrimPrefix(r.Operation, "/")}
}

// WithCheck replaces the check made for each request, for example to ask
// about the object named in r.Message or to add contextual tuples. It
// returns a.
func (a *Authorizer) WithCheck(f func(authz.Request) client.ClientCheckRequest) *Authorizer {
	a.check = f
	return a
}

// Allow asks OpenFGA whether r is allowed.
func (a *Authorizer) Allow(ctx context.Context, r authz.Request) (bool, error) {
	if a.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.timeout)
		defer cancel()
	}
	res, err := a.c.Check(ctx).Body(a.check(r)).Execute()
	if err != nil {
		return false, err
	}
	return res.GetAllowed(), nil
}

// Unwrap returns the OpenFGA client, for writing tuples and models.
func (a *Authorizer) Unwrap() *client.OpenFgaClient { return a.c }
