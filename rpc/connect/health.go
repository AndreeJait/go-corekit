package connect

import (
	"context"
	"fmt"
	"net/http"

	connectrpc "connectrpc.com/connect"
	"connectrpc.com/grpchealth"
	"connectrpc.com/grpcreflect"

	"github.com/AndreeJait/go-corekit/health"
)

// HealthChecker answers the standard gRPC health check
// (grpc.health.v1.Health) from h, the same checks as the HTTP readiness
// endpoint:
//
//   - service "" (what Kubernetes gRPC probes ask) or one of services:
//     serving if every check of h is up;
//   - the name of a check of h, for example "postgres": that check alone;
//   - any other name: a not_found error, as the gRPC health spec says.
func HealthChecker(h *health.Health, services ...string) grpchealth.Checker {
	known := map[string]bool{"": true}
	for _, s := range services {
		known[s] = true
	}
	return checker{h: h, services: known}
}

type checker struct {
	h        *health.Health
	services map[string]bool
}

func (c checker) Check(ctx context.Context, req *grpchealth.CheckRequest) (*grpchealth.CheckResponse, error) {
	rep := c.h.Check(ctx)
	status := rep.Status
	if !c.services[req.Service] {
		res, ok := rep.Checks[req.Service]
		if !ok {
			return nil, connectrpc.NewError(connectrpc.CodeNotFound, fmt.Errorf("unknown service %q", req.Service))
		}
		status = res.Status
	}
	if status == health.StatusUp {
		return &grpchealth.CheckResponse{Status: grpchealth.StatusServing}, nil
	}
	return &grpchealth.CheckResponse{Status: grpchealth.StatusNotServing}, nil
}

// MountHealthAndReflection adds to mux the gRPC health service (see
// [HealthChecker]) and server reflection (v1 and v1alpha), so tools such as
// grpcurl and grpcui can list and call services without .proto files.
// services are the full names of the services to list, for example
// ordersv1connect.OrderServiceName.
func MountHealthAndReflection(mux *http.ServeMux, h *health.Health, services ...string) {
	mux.Handle(grpchealth.NewHandler(HealthChecker(h, services...)))
	reflector := grpcreflect.NewStaticReflector(append([]string{grpchealth.HealthV1ServiceName}, services...)...)
	mux.Handle(grpcreflect.NewHandlerV1(reflector))
	mux.Handle(grpcreflect.NewHandlerV1Alpha(reflector))
}
