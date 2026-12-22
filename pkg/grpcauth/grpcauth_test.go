package grpcauth

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/types/known/emptypb"
)

const testToken = "0123456789abcdef0123456789abcdef"

// probeService is a two-method gRPC service, one unary and one
// server-streaming, so both interceptors are exercised without borrowing a
// real goscape service.
type probeService interface {
	Unary(context.Context, *emptypb.Empty) (*emptypb.Empty, error)
	Stream(*emptypb.Empty, grpc.ServerStream) error
}

type probe struct{ unaryCalls, streamCalls int }

func (p *probe) Unary(context.Context, *emptypb.Empty) (*emptypb.Empty, error) {
	p.unaryCalls++
	return &emptypb.Empty{}, nil
}

func (p *probe) Stream(_ *emptypb.Empty, ss grpc.ServerStream) error {
	p.streamCalls++
	return ss.SendMsg(&emptypb.Empty{})
}

var probeDesc = grpc.ServiceDesc{
	ServiceName: "grpcauth.test.Probe",
	HandlerType: (*probeService)(nil),
	Methods: []grpc.MethodDesc{{
		MethodName: "Unary",
		Handler: func(srv any, ctx context.Context, dec func(any) error, interceptor grpc.UnaryServerInterceptor) (any, error) {
			in := new(emptypb.Empty)
			if err := dec(in); err != nil {
				return nil, err
			}
			if interceptor == nil {
				return srv.(probeService).Unary(ctx, in)
			}
			info := &grpc.UnaryServerInfo{Server: srv, FullMethod: "/grpcauth.test.Probe/Unary"}
			return interceptor(ctx, in, info, func(ctx context.Context, req any) (any, error) {
				return srv.(probeService).Unary(ctx, req.(*emptypb.Empty))
			})
		},
	}},
	Streams: []grpc.StreamDesc{{
		StreamName:    "Stream",
		ServerStreams: true,
		Handler: func(srv any, stream grpc.ServerStream) error {
			in := new(emptypb.Empty)
			if err := stream.RecvMsg(in); err != nil {
				return err
			}
			return srv.(probeService).Stream(in, stream)
		},
	}},
}

// startProbe serves the probe and the health service behind
// ServerOptions(serverToken) and returns the probe plus a connection that
// carries DialOptions(clientToken).
func startProbe(t *testing.T, serverToken, clientToken string, log *slog.Logger) (*probe, *grpc.ClientConn) {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(ServerOptions(serverToken, log)...)
	p := &probe{}
	srv.RegisterService(&probeDesc, p)
	grpc_health_v1.RegisterHealthServer(srv, health.NewServer())
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	opts := append([]grpc.DialOption{
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	}, DialOptions(clientToken)...)
	conn, err := grpc.NewClient("passthrough:///probe", opts...)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.Close() })
	return p, conn
}

func callUnary(ctx context.Context, conn *grpc.ClientConn) error {
	return conn.Invoke(ctx, "/grpcauth.test.Probe/Unary", &emptypb.Empty{}, &emptypb.Empty{})
}

func callStream(ctx context.Context, conn *grpc.ClientConn) error {
	stream, err := conn.NewStream(ctx, &probeDesc.Streams[0], "/grpcauth.test.Probe/Stream")
	if err != nil {
		return err
	}
	if err := stream.SendMsg(&emptypb.Empty{}); err != nil {
		return err
	}
	if err := stream.CloseSend(); err != nil {
		return err
	}
	return stream.RecvMsg(&emptypb.Empty{})
}

func TestServerRefusesCallersWithoutTheToken(t *testing.T) {
	for _, tc := range []struct {
		name        string
		clientToken string
	}{
		{"no token", ""},
		{"wrong token", strings.Repeat("x", MinTokenLength)},
		{"token with a suffix", testToken + "x"},
		{"prefix of the token", testToken[:len(testToken)-1]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, conn := startProbe(t, testToken, tc.clientToken, nil)
			if err := callUnary(t.Context(), conn); status.Code(err) != codes.Unauthenticated {
				t.Errorf("unary: got %v, want Unauthenticated", err)
			}
			if err := callStream(t.Context(), conn); status.Code(err) != codes.Unauthenticated {
				t.Errorf("stream: got %v, want Unauthenticated", err)
			}
			if p.unaryCalls != 0 || p.streamCalls != 0 {
				t.Errorf("handlers ran for a refused caller: unary=%d stream=%d", p.unaryCalls, p.streamCalls)
			}
		})
	}
}

func TestServerAcceptsTheToken(t *testing.T) {
	p, conn := startProbe(t, testToken, testToken, nil)
	if err := callUnary(t.Context(), conn); err != nil {
		t.Fatalf("unary: %v", err)
	}
	if err := callStream(t.Context(), conn); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if p.unaryCalls != 1 || p.streamCalls != 1 {
		t.Fatalf("handler calls: unary=%d stream=%d, want 1 and 1", p.unaryCalls, p.streamCalls)
	}
}

// A second authorization value must not let a caller in: the check asks for
// exactly one, so "the right token somewhere in the list" is not enough to
// hide a wrong one in front of a proxy that only inspects the first.
func TestServerRefusesTwoAuthorizationValues(t *testing.T) {
	_, conn := startProbe(t, testToken, "", nil)
	ctx := metadata.AppendToOutgoingContext(t.Context(),
		"authorization", "Bearer "+testToken, "authorization", "Bearer "+testToken)
	if err := callUnary(ctx, conn); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("got %v, want Unauthenticated", err)
	}
}

func TestHealthServiceNeedsNoToken(t *testing.T) {
	_, conn := startProbe(t, testToken, "", nil)
	resp, err := grpc_health_v1.NewHealthClient(conn).Check(t.Context(), &grpc_health_v1.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("health check without a token: %v", err)
	}
	if resp.Status != grpc_health_v1.HealthCheckResponse_SERVING {
		t.Fatalf("status = %v, want SERVING", resp.Status)
	}
}

// With no token configured nothing changes: no interceptor, no credentials,
// and a caller that sends a token anyway is served like any other.
func TestEmptyTokenIsOff(t *testing.T) {
	if opts := ServerOptions("", nil); opts != nil {
		t.Errorf("ServerOptions(\"\") = %d options, want none", len(opts))
	}
	if opts := DialOptions(""); opts != nil {
		t.Errorf("DialOptions(\"\") = %d options, want none", len(opts))
	}
	p, conn := startProbe(t, "", testToken, nil)
	if err := callUnary(t.Context(), conn); err != nil {
		t.Fatalf("unary against an open server: %v", err)
	}
	if p.unaryCalls != 1 {
		t.Fatalf("unary calls = %d, want 1", p.unaryCalls)
	}
}

func TestRejectionsAreLoggedButNotOncePerCall(t *testing.T) {
	var buf bytes.Buffer
	log := slog.New(slog.NewTextHandler(&buf, nil))
	_, conn := startProbe(t, testToken, "", log)
	for range 5 {
		if err := callUnary(t.Context(), conn); status.Code(err) != codes.Unauthenticated {
			t.Fatalf("got %v, want Unauthenticated", err)
		}
	}
	out := buf.String()
	if n := strings.Count(out, "rejected a gRPC caller"); n != 1 {
		t.Fatalf("%d log lines for 5 rejections inside one interval, want 1:\n%s", n, out)
	}
	if !strings.Contains(out, "/grpcauth.test.Probe/Unary") {
		t.Errorf("log line does not name the method:\n%s", out)
	}
	if strings.Contains(out, testToken) {
		t.Errorf("log line contains the token:\n%s", out)
	}
}

func TestConfigValidate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		token   string
		wantErr string
	}{
		{"empty is off", "", ""},
		{"long enough", testToken, ""},
		{"too short", testToken[:MinTokenLength-1], "at least 32 characters"},
		{"space inside", testToken[:20] + " " + testToken[20:], "printable ASCII"},
		{"trailing newline", testToken + "\n", "printable ASCII"},
		{"non-ASCII", testToken + "é", "printable ASCII"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := (&Config{Token: tc.token}).Validate()
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Validate: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("Validate = %v, want an error containing %q", err, tc.wantErr)
			}
			if err != nil && tc.token != "" && strings.Contains(err.Error(), tc.token) {
				t.Fatalf("the error repeats the token: %v", err)
			}
		})
	}
}

func TestWarnIfOpen(t *testing.T) {
	for _, tc := range []struct {
		name, token, addr string
		wantWarn          bool
	}{
		{"all interfaces, no token", "", "0.0.0.0", true},
		{"empty address, no token", "", "", true},
		{"host name, no token", "", "login.internal", true},
		{"IPv6 any, no token", "", "::", true},
		{"loopback v4, no token", "", "127.0.0.1", false},
		{"loopback v6, no token", "", "::1", false},
		{"localhost, no token", "", "localhost", false},
		{"all interfaces, token set", testToken, "0.0.0.0", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			WarnIfOpen(slog.New(slog.NewTextHandler(&buf, nil)), "login", tc.token, tc.addr)
			if got := buf.Len() > 0; got != tc.wantWarn {
				t.Fatalf("warned = %v, want %v (%q)", got, tc.wantWarn, buf.String())
			}
		})
	}
	WarnIfOpen(nil, "login", "", "0.0.0.0") // a nil logger must not panic
}
