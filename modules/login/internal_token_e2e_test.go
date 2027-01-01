package login_test

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"uuid"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/zsrv/goscape/modules/account"
	"github.com/zsrv/goscape/modules/login"
	"github.com/zsrv/goscape/pkg/dskit/services"
	"github.com/zsrv/goscape/pkg/gamedb"
	"github.com/zsrv/goscape/pkg/grpcauth"
	"github.com/zsrv/goscape/pkg/loginpb"
	"github.com/zsrv/goscape/pkg/util/testport"
)

// TestE2E_InternalTokenLoginToAccount runs an account module that asks for
// the shared secret on VerifyGameLogin, and two login modules in account
// mode in front of it: one configured with the secret, one without.
//
// The first must get its password check answered. The second is a
// misconfigured deployment, and it must fail the way a dead account service
// does — a gRPC error the world turns into "login server offline" — never as
// a wrong-password answer, which would tell every player their password is
// wrong, and never as a login that skipped the check.
func TestE2E_InternalTokenLoginToAccount(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	dir := t.TempDir()
	var dbCfg gamedb.Config
	dbCfg.Backend = gamedb.BackendSQLite
	dbCfg.SQLite.DSN = filepath.Join(dir, "e2e.db")
	logger := slog.New(slog.DiscardHandler)

	db, err := gamedb.Open(dbCfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	acctHTTP, acctGRPC := testport.Free(t), testport.Free(t)
	acctCfg := account.NewTestConfig()
	acctCfg.Enable = true
	acctCfg.HTTPListenPort = acctHTTP
	acctCfg.GRPCListenPort = acctGRPC
	acctCfg.PublicURL = fmt.Sprintf("http://127.0.0.1:%d", acctHTTP)
	acctCfg.InternalToken = token
	acctMod, err := account.New(acctCfg, dbCfg, logger)
	if err != nil {
		t.Fatal(err)
	}
	if err := services.StartAndAwaitRunning(t.Context(), acctMod); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = services.StopAndAwaitTerminated(t.Context(), acctMod) })

	// startLogin runs a login module in account mode whose own shared secret
	// is loginToken, and returns a client that presents that same secret.
	startLogin := func(t *testing.T, loginToken string) loginpb.LoginServiceClient {
		t.Helper()
		port := testport.Free(t)
		cfg := login.NewTestConfig()
		cfg.Enable = true
		cfg.GRPCListenPort = port
		cfg.SavePath = filepath.Join(dir, "players")
		cfg.AuthMode = login.AuthModeAccount
		cfg.AccountGRPCAddress = fmt.Sprintf("127.0.0.1:%d", acctGRPC)
		cfg.AutoRegister = false
		cfg.InternalToken = loginToken
		mod, err := login.New(cfg, dbCfg, logger)
		if err != nil {
			t.Fatal(err)
		}
		if err := services.StartAndAwaitRunning(t.Context(), mod); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = services.StopAndAwaitTerminated(t.Context(), mod) })

		opts := append([]grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials())}, grpcauth.DialOptions(loginToken)...)
		conn, err := grpc.NewClient(fmt.Sprintf("127.0.0.1:%d", port), opts...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return loginpb.NewLoginServiceClient(conn)
	}
	req := &loginpb.PlayerLoginRequest{
		SessionUuid: uuid.New().String(),
		NodeId:      10, Profile: "main", Username: "nobody",
		Password: "whatever", RemoteAddress: "127.0.0.1:9", Uid: 1,
	}

	t.Run("login holds the secret", func(t *testing.T) {
		resp, err := startLogin(t, token).PlayerLogin(t.Context(), req)
		if err != nil {
			t.Fatalf("PlayerLogin: %v", err)
		}
		// No such character: the account service was asked and said so.
		if resp.Result != loginpb.LoginResult_LOGIN_RESULT_INVALID_CREDENTIALS {
			t.Fatalf("result = %v, want INVALID_CREDENTIALS", resp.Result)
		}
	})

	t.Run("login lacks the secret", func(t *testing.T) {
		resp, err := startLogin(t, "").PlayerLogin(t.Context(), req)
		if status.Code(err) != codes.Unavailable {
			t.Fatalf("PlayerLogin = (%v, %v), want an Unavailable error", resp, err)
		}
		if !strings.Contains(err.Error(), "internal_grpc.token") {
			t.Fatalf("the error does not name the setting to fix: %v", err)
		}
	})
}
