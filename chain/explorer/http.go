package explorer

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"sync/atomic"

	gethrpc "github.com/ethereum/go-ethereum/rpc"
	"github.com/gorilla/mux"

	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/server"
	evmrpc "github.com/cosmos/evm/rpc"
	"github.com/cosmos/evm/rpc/backend"
	"github.com/cosmos/evm/rpc/stream"
)

// ------------------------------------------------------------------ REST (/nira/v1, API server)

// RegisterREST mounts the explorer under /nira/v1 on the Cosmos API server router.
func RegisterREST(r *mux.Router, s *Service) {
	h := func(fn func(*http.Request) (any, error)) http.HandlerFunc {
		return func(w http.ResponseWriter, req *http.Request) {
			v, err := fn(req)
			w.Header().Set("Content-Type", "application/json")
			if err != nil {
				code := http.StatusInternalServerError
				switch {
				case errors.Is(err, ErrNotFound):
					code = http.StatusNotFound
				case errors.Is(err, errBadRequest):
					code = http.StatusBadRequest
				}
				w.WriteHeader(code)
				_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
			w.Header().Set("Cache-Control", "public, max-age=1") // one block
			_ = json.NewEncoder(w).Encode(v)
		}
	}
	v1 := r.PathPrefix("/nira/v1").Methods(http.MethodGet).Subrouter()
	v1.HandleFunc("/chain", h(func(*http.Request) (any, error) { return s.ChainInfo() }))
	v1.HandleFunc("/consensus", h(func(*http.Request) (any, error) { return s.Consensus() }))
	v1.HandleFunc("/committee", h(func(*http.Request) (any, error) { return s.Committee() }))
	v1.HandleFunc("/validators", h(func(r *http.Request) (any, error) {
		from, err1 := qUint(r, "from")
		limit, err2 := qUint(r, "limit")
		if err := errors.Join(err1, err2); err != nil {
			return nil, err
		}
		return s.Validators(from, limit, r.URL.Query().Get("status"))
	}))
	v1.HandleFunc("/validators/{key}", h(func(r *http.Request) (any, error) { return s.Validator(mux.Vars(r)["key"]) }))
	v1.HandleFunc("/checkpoints", h(func(r *http.Request) (any, error) {
		limit, err := qUint(r, "limit")
		if err != nil {
			return nil, err
		}
		return s.Checkpoints(int(min(limit, 50)))
	}))
	v1.HandleFunc("/checkpoints/{height:[0-9]+}", h(func(r *http.Request) (any, error) {
		n, _ := strconv.ParseUint(mux.Vars(r)["height"], 10, 64)
		return s.Checkpoint(n)
	}))
	v1.HandleFunc("/rewards", h(func(*http.Request) (any, error) { return s.Rewards() }))
	v1.HandleFunc("/supply", h(func(*http.Request) (any, error) { return s.Supply() }))
}

var errBadRequest = errors.New("bad request")

func qUint(r *http.Request, name string) (uint64, error) {
	s := r.URL.Query().Get(name)
	if s == "" {
		return 0, nil
	}
	n, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return 0, errors.Join(errBadRequest, errors.New(name+": not an unsigned integer"))
	}
	return n, nil
}

// ------------------------------------------------------------------ JSON-RPC (nira_*, :8545)

// Namespace is the JSON-RPC namespace; enable it with json-rpc.api = "eth,net,web3,nira".
const Namespace = "nira"

var current atomic.Pointer[Service]

// SetService publishes the app's explorer to the JSON-RPC namespace (the JSON-RPC server is
// started by cosmos/evm without access to the app).
func SetService(s *Service) { current.Store(s) }

func init() {
	if err := evmrpc.RegisterAPINamespace(Namespace, func(*server.Context, client.Context, *stream.RPCStream, backend.BackendI) []gethrpc.API {
		return []gethrpc.API{{Namespace: Namespace, Version: "1.0", Service: &RPC{}, Public: true}}
	}); err != nil {
		panic(err)
	}
}

// RPC methods: nira_chainInfo, nira_consensus, nira_committee, nira_validators, nira_validator,
// nira_checkpoint, nira_checkpoints, nira_lastFinalized, nira_rewards, nira_supply.
type RPC struct{}

var errNotReady = errors.New("nira explorer not ready")

func svc() (*Service, error) {
	if s := current.Load(); s != nil {
		return s, nil
	}
	return nil, errNotReady
}

func (RPC) ChainInfo() (*ChainInfo, error) {
	return call(func(s *Service) (*ChainInfo, error) { return s.ChainInfo() })
}
func (RPC) Consensus() (*Consensus, error) {
	return call(func(s *Service) (*Consensus, error) { return s.Consensus() })
}
func (RPC) Committee() (*Committee, error) {
	return call(func(s *Service) (*Committee, error) { return s.Committee() })
}
func (RPC) Rewards() (*Rewards, error) {
	return call(func(s *Service) (*Rewards, error) { return s.Rewards() })
}
func (RPC) Supply() (*Supply, error) {
	return call(func(s *Service) (*Supply, error) { return s.Supply() })
}

func (RPC) Validators(from, limit uint64, status *string) (*ValidatorPage, error) {
	st := ""
	if status != nil {
		st = *status
	}
	return call(func(s *Service) (*ValidatorPage, error) { return s.Validators(from, limit, st) })
}

func (RPC) Validator(key string) (*Validator, error) {
	return call(func(s *Service) (*Validator, error) { return s.Validator(key) })
}

func (RPC) Checkpoint(h uint64) (*Checkpoint, error) {
	return call(func(s *Service) (*Checkpoint, error) { return s.Checkpoint(h) })
}

func (RPC) Checkpoints(limit int) ([]*Checkpoint, error) {
	return call(func(s *Service) ([]*Checkpoint, error) { return s.Checkpoints(limit) })
}

// LastFinalized returns the newest checkpoint finalized by the whole validator pool.
func (RPC) LastFinalized() (map[string]any, error) {
	return call(func(s *Service) (map[string]any, error) {
		c, err := s.Consensus()
		if err != nil {
			return nil, err
		}
		return map[string]any{"height": c.LastFinalizedHeight, "hash": c.LastFinalizedHash, "lag_blocks": c.FinalityLagBlocks}, nil
	})
}

func call[T any](fn func(*Service) (T, error)) (T, error) {
	s, err := svc()
	if err != nil {
		var zero T
		return zero, err
	}
	return fn(s)
}
