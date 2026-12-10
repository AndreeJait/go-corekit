package httpx_test

import (
	"net/http"
	"testing"

	"github.com/AndreeJait/go-corekit/httpx"
	"github.com/AndreeJait/go-corekit/httpx/httpxtest"
)

// The plain net/http setup is the reference the other adapters are held to.
func TestSuite(t *testing.T) {
	httpxtest.Run(t, func(_ *testing.T, opts httpxtest.Options) http.Handler {
		mux := http.NewServeMux()
		for _, rt := range opts.Routes {
			mux.Handle(rt.Method+" "+rt.Path, httpx.Handle(rt.Handler))
		}
		return httpx.Chain(mux, httpx.RequestID(), httpx.AccessLog(opts.Log), httpx.Recover(opts.Log), httpx.Timeout(opts.Timeout))
	})
}
