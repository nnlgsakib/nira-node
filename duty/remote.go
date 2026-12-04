package duty

import (
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"strings"
	"sync"
	"time"

	"cosmossdk.io/log/v2"
	cmtcrypto "github.com/cometbft/cometbft/crypto"
	"github.com/cometbft/cometbft/p2p"
	"github.com/cometbft/cometbft/p2p/conn"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// Remote signer (Q17): the duty key and its Guard live in `nirad duty signer`, on another host.
// Node and signer talk over CometBFT's SecretConnection (X25519 + ChaCha20-Poly1305, both sides
// authenticated by ed25519 keys) and each pins the other's p2p ID. One signer may serve several
// nodes (failover); its single Guard then keeps them from double-attesting.

type request struct {
	Op         string         `json:"op"` // address | envelope | attest | secret | recovery
	ValidUntil uint64         `json:"valid_until,omitempty"`
	To         common.Address `json:"to,omitempty"`
	Data       hexutil.Bytes  `json:"data,omitempty"`
	Height     uint64         `json:"height,omitempty"`
	Hash       common.Hash    `json:"hash,omitempty"`
	Epoch      uint32         `json:"epoch,omitempty"`
}

type response struct {
	Result hexutil.Bytes `json:"result,omitempty"`
	Error  string        `json:"error,omitempty"`
}

const remoteTimeout = 5 * time.Second

// Serve answers signing requests from allowed nodes until ln is closed.
func Serve(ln net.Listener, id cmtcrypto.PrivKey, allow map[p2p.ID]bool, s *LocalSigner, logger log.Logger) error {
	for {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(remoteTimeout))
			sc, err := conn.MakeSecretConnection(c, id)
			if err != nil {
				logger.Info("signer: handshake failed", "remote", c.RemoteAddr(), "err", err)
				return
			}
			peer := p2p.PubKeyToID(sc.RemotePubKey())
			if !allow[peer] {
				logger.Error("signer: node not allowed", "node_id", peer, "remote", c.RemoteAddr())
				return
			}
			logger.Info("signer: node connected", "node_id", peer)
			_ = c.SetDeadline(time.Time{})
			dec, enc := json.NewDecoder(sc), json.NewEncoder(sc)
			for {
				var req request
				if err := dec.Decode(&req); err != nil {
					logger.Info("signer: node disconnected", "node_id", peer, "err", err)
					return
				}
				res := handle(s, req)
				if res.Error != "" {
					logger.Error("signer: refused", "node_id", peer, "op", req.Op, "height", req.Height, "err", res.Error)
				}
				if err := enc.Encode(res); err != nil {
					return
				}
			}
		}()
	}
}

func handle(s *LocalSigner, r request) response {
	var out []byte
	var err error
	switch r.Op {
	case "address":
		out = s.Address().Bytes()
	case "envelope":
		out, err = s.SignEnvelope(r.ValidUntil, r.To, r.Data)
	case "attest":
		out, err = s.SignAttestation(r.Height, r.Hash)
	case "recovery":
		out, err = s.SignRecovery(int64(r.Height), r.Hash)
	case "secret":
		var h common.Hash
		h, err = s.Secret(r.Epoch)
		out = h.Bytes()
	default:
		err = fmt.Errorf("unknown op %q", r.Op)
	}
	if err != nil {
		return response{Error: err.Error()}
	}
	return response{Result: out}
}

// RemoteSigner is the node side: it dials the signer, pins its ID, and reconnects on error.
type RemoteSigner struct {
	Addr     string // host:port
	ServerID p2p.ID
	Key      cmtcrypto.PrivKey // this node's p2p key (node_key.json): its ID is on the signer's allow list

	mu   sync.Mutex
	c    net.Conn
	dec  *json.Decoder
	enc  *json.Encoder
	addr common.Address
}

// NewRemoteSigner connects once and fetches the duty address (fails fast on misconfiguration).
func NewRemoteSigner(addr string, serverID p2p.ID, key cmtcrypto.PrivKey) (*RemoteSigner, error) {
	r := &RemoteSigner{Addr: strings.TrimPrefix(addr, "tcp://"), ServerID: serverID, Key: key}
	out, err := r.call(request{Op: "address"})
	if err != nil {
		return nil, err
	}
	r.addr = common.BytesToAddress(out)
	return r, nil
}

func (r *RemoteSigner) call(req request) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.c == nil {
		c, err := net.DialTimeout("tcp", r.Addr, remoteTimeout)
		if err != nil {
			return nil, fmt.Errorf("duty signer %s: %w", r.Addr, err)
		}
		_ = c.SetDeadline(time.Now().Add(remoteTimeout))
		sc, err := conn.MakeSecretConnection(c, r.Key)
		if err != nil {
			c.Close()
			return nil, fmt.Errorf("duty signer %s: handshake: %w", r.Addr, err)
		}
		if got := p2p.PubKeyToID(sc.RemotePubKey()); got != r.ServerID {
			c.Close()
			return nil, fmt.Errorf("duty signer %s: identity %s, expected %s", r.Addr, got, r.ServerID)
		}
		r.c, r.dec, r.enc = c, json.NewDecoder(sc), json.NewEncoder(sc)
	}
	_ = r.c.SetDeadline(time.Now().Add(remoteTimeout))
	var res response
	err := r.enc.Encode(req)
	if err == nil {
		err = r.dec.Decode(&res)
	}
	if err != nil {
		r.c.Close()
		r.c = nil
		return nil, fmt.Errorf("duty signer %s: %w", r.Addr, err)
	}
	if res.Error != "" {
		return nil, fmt.Errorf("duty signer: %s", res.Error)
	}
	return res.Result, nil
}

func (r *RemoteSigner) Address() common.Address { return r.addr }

func (r *RemoteSigner) SignEnvelope(validUntil uint64, to common.Address, data []byte) ([]byte, error) {
	return r.call(request{Op: "envelope", ValidUntil: validUntil, To: to, Data: data})
}

func (r *RemoteSigner) SignAttestation(height uint64, hash common.Hash) ([]byte, error) {
	return r.call(request{Op: "attest", Height: height, Hash: hash})
}

func (r *RemoteSigner) SignRecovery(haltHeight int64, stateHash common.Hash) ([]byte, error) {
	return r.call(request{Op: "recovery", Height: uint64(haltHeight), Hash: stateHash})
}

func (r *RemoteSigner) Secret(e uint32) (common.Hash, error) {
	out, err := r.call(request{Op: "secret", Epoch: e})
	return common.BytesToHash(out), err
}

// chainIDOf is a helper for callers that only have the signer's chain id as a string flag.
func chainIDOf(s string) (*big.Int, error) {
	n, ok := new(big.Int).SetString(s, 10)
	if !ok || n.Sign() <= 0 {
		return nil, fmt.Errorf("bad chain id %q", s)
	}
	return n, nil
}
