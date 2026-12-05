package nira

import (
	"errors"
	"math/big"
	"os"
	"sync"
	"syscall"
	"time"

	"cosmossdk.io/log/v2"
	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/spf13/cast"
	"github.com/spf13/cobra"

	sdkserver "github.com/cosmos/cosmos-sdk/server"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"

	"nira/duty"
	"nira/sysabi"
	"nira/x/sysvalset"
)

// Automatic halt recovery, running-node side: halt watcher, vote gossip, quorum. The restart
// phases (export, vote + consensus-key lock, apply) are in x/sysvalset/recovery_auto.go.
//
// app.toml:
//
//	[nira]
//	recovery-auto = true            # default true
//	recovery-halt-timeout = "30m"   # no block for this long ⇒ the node votes to recover

const (
	defaultHaltTimeout = 30 * time.Minute // P-FIN-halt_timeout
	voteResend         = 30 * time.Second // re-gossip every vote, for nodes that joined later
	// after a recovery, its quorum votes are relayed for this many blocks: a validator that was
	// offline during the vote reaches the quorum itself and follows (≈ 1 day at 2 s)
	relayBlocks = 43_200
	// after the quorum, the node gossips all votes once more and waits this long before restarting
	quorumLinger = 5 * time.Second
	watchEvery   = 10 * time.Second
)

// errNotVoting: no recovery in progress here (yet); the mempool may offer the vote again later.
var errNotVoting = errors.New("recovery: not collecting votes")

type recoveryNode struct {
	home    string
	pvState string
	timeout time.Duration
	chainID *big.Int
	log     log.Logger
	view    func(h int64, to common.Address, a abi.ABI, method string, args ...any) ([]any, error)
	height  func() int64

	mu        sync.Mutex
	last      time.Time
	state     *sysvalset.AutoRecovery
	active    int
	committee []uint64
	sigs      map[uint64]string // validator id → signature
	txs       [][]byte
	fresh     [][]byte
	resent    time.Time
	stopping  bool
	relay     *sysvalset.AutoRecovery // last applied recovery, its votes relayed
}

// RecoveryPreStart (start command, before CometBFT loads) runs the restart-time phase and tells
// the app to watch for a halt.
func RecoveryPreStart(cmd *cobra.Command) error {
	sc := sdkserver.GetServerContextFromCmd(cmd)
	v, cfg := sc.Viper, sc.Config
	home := cfg.RootDir
	v.Set("nira.recovery-watch", true)
	v.Set("nira.recovery-pv-state", cfg.PrivValidatorStateFile())
	var signer func() (duty.Signer, error)
	addr, id := cast.ToString(v.Get("nira.duty-signer")), cast.ToString(v.Get("nira.duty-signer-id"))
	if _, err := os.Stat(duty.KeyFile(home)); addr != "" || err == nil {
		chainID := new(big.Int).SetUint64(cast.ToUint64(v.Get("evm.evm-chain-id")))
		signer = func() (duty.Signer, error) { return duty.NewSigner(home, addr, id, chainID) }
	}
	return sysvalset.RecoveryPreStart(home, cfg.PrivValidatorStateFile(), cfg.DBDir(), cfg.DBBackend, cfg.GenesisFile(), signer, sc.Logger.With("module", "nira-recovery"))
}

func (app *NiraApp) setupRecovery(home string, opts servertypes.AppOptions) {
	if !cast.ToBool(opts.Get("nira.recovery-watch")) { // not `nirad start` (export, queries, tests)
		return
	}
	logger := app.Logger().With("module", "nira-recovery")
	timeout := defaultHaltTimeout
	if s := cast.ToString(opts.Get("nira.recovery-halt-timeout")); s != "" {
		d, err := time.ParseDuration(s)
		if err != nil {
			panic("app.toml [nira] recovery-halt-timeout: " + err.Error())
		}
		timeout = d
	}
	auto := opts.Get("nira.recovery-auto") == nil || cast.ToBool(opts.Get("nira.recovery-auto"))
	if v := opts.Get("consensus.create_empty_blocks"); v != nil && !cast.ToBool(v) {
		logger.Warn("automatic halt recovery off: create_empty_blocks = false makes an idle chain look halted")
		auto = false
	}
	rn := &recoveryNode{
		home: home, pvState: cast.ToString(opts.Get("nira.recovery-pv-state")), timeout: timeout,
		chainID: app.dutyChainID(), log: logger, view: app.Explorer.ViewAt, height: app.LastBlockHeight,
		last: time.Now(), sigs: map[uint64]string{},
	}
	st, err := sysvalset.LoadAutoRecovery(home)
	if err != nil {
		panic(err)
	}
	rn.state = st
	if st == nil {
		rn.relay = sysvalset.LastRecovery(home)
	}
	app.recovery = rn
	if st != nil && st.Phase == sysvalset.PhaseVote {
		logger.Warn("halt recovery: collecting votes; this node's consensus key is locked", "halt_height", st.HaltHeight, "state_hash", st.StateHash)
	}
	if auto || st != nil {
		go rn.watch(auto)
	}
}

func (rn *recoveryNode) watch(auto bool) {
	for range time.Tick(watchEvery) {
		rn.mu.Lock()
		switch {
		case rn.state == nil && auto:
			h := rn.height()
			if h > 0 && time.Since(rn.last) > rn.timeout && !rn.stopping {
				rn.state = &sysvalset.AutoRecovery{Phase: sysvalset.PhaseExport, HaltHeight: h}
				if err := rn.state.Save(rn.home); err != nil {
					rn.log.Error("halt recovery: cannot write state", "err", err)
					rn.state = nil
					break
				}
				rn.log.Warn("halt recovery: no block for the halt timeout; restarting to vote", "halt_height", h, "timeout", rn.timeout)
				rn.shutdown()
			}
		case rn.state != nil && rn.state.Phase == sysvalset.PhaseVote && rn.active == 0:
			rn.loadPool() // the app is ready now; counts own vote
		}
		rn.mu.Unlock()
	}
}

// loadPool reads the Active pool size and the committee at the halt (the node's state is at H).
func (rn *recoveryNode) loadPool() {
	out, err := rn.view(rn.state.HaltHeight, sysabi.Staking, sysabi.StakingABI, "activeCount")
	if err != nil {
		rn.log.Error("halt recovery: activeCount", "err", err)
		return
	}
	c, err := rn.view(rn.state.HaltHeight, sysabi.Committee, sysabi.CommitteeABI, "getCommittee")
	if err != nil {
		rn.log.Error("halt recovery: getCommittee", "err", err)
		return
	}
	rn.active, rn.committee = int(out[0].(uint32)), c[0].([]uint64)
	if rn.state.Vote != nil {
		if err := rn.addLocked(rn.state.Vote); err != nil {
			rn.log.Error("halt recovery: own vote not counted", "err", err)
		}
	}
}

// Add takes a recovery vote from CheckTx/InsertTx.
func (rn *recoveryNode) Add(tx []byte) error {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	return rn.addLocked(tx)
}

func (rn *recoveryNode) addLocked(tx []byte) error {
	if rn.state == nil || rn.state.Phase != sysvalset.PhaseVote || rn.active == 0 {
		return errNotVoting
	}
	v, err := duty.ParseRecoveryVote(tx, rn.chainID)
	if err != nil {
		return err
	}
	if v.HaltHeight != rn.state.HaltHeight || v.StateHash != rn.state.StateHash {
		return errors.New("recovery vote for another halt height or state")
	}
	out, err := rn.view(rn.state.HaltHeight, sysabi.Staking, sysabi.StakingABI, "idOfDuty", v.Signer)
	if err != nil {
		return err
	}
	id := out[0].(uint64)
	if id == 0 {
		return errors.New("recovery vote: not a duty key")
	}
	if _, dup := rn.sigs[id]; dup {
		return errors.New("recovery vote: duplicate")
	}
	if out, err = rn.view(rn.state.HaltHeight, sysabi.Staking, sysabi.StakingABI, "getValidator", id); err != nil {
		return err
	}
	var val sysabi.Validator
	abi.ConvertType(out[0], &val)
	if sysabi.StatusName(val.Status) != "active" {
		return errors.New("recovery vote: validator not active")
	}
	rn.sigs[id] = hexutil.Encode(v.Sig)
	rn.txs = append(rn.txs, tx)
	rn.fresh = append(rn.fresh, tx)
	signers := make(map[uint64]bool, len(rn.sigs))
	sigs := make([]string, 0, len(rn.sigs))
	for id, s := range rn.sigs {
		signers[id] = true
		sigs = append(sigs, s)
	}
	rn.log.Info("halt recovery: vote", "validator", id, "votes", len(sigs), "active", rn.active)
	if sysvalset.RecoveryQuorum(signers, rn.active, rn.committee) == nil && !rn.stopping {
		if err := sysvalset.FinishRecovery(rn.home, rn.state, sigs, rn.txs); err != nil {
			rn.log.Error("halt recovery: cannot write the recovery genesis", "err", err)
			return nil
		}
		rn.log.Warn("halt recovery: quorum reached; restarting into the recovered chain", "votes", len(sigs), "halt_height", rn.state.HaltHeight)
		// hand every vote on before leaving: peers that missed the last one reach the quorum now,
		// not at the next relay from the recovered chain
		rn.resent = time.Time{}
		rn.stopping = true
		time.AfterFunc(quorumLinger, rn.shutdown)
	}
	return nil
}

// Reap: new votes, and every vote again every voteResend.
func (rn *recoveryNode) Reap() [][]byte {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	if r := rn.relay; r != nil && rn.height() < r.HaltHeight+relayBlocks && time.Since(rn.resent) > voteResend {
		rn.resent = time.Now()
		out := make([][]byte, len(r.Votes))
		for i, v := range r.Votes {
			out[i] = v
		}
		return out
	}
	if len(rn.txs) > 0 && time.Since(rn.resent) > voteResend {
		rn.resent, rn.fresh = time.Now(), nil
		return append([][]byte{}, rn.txs...)
	}
	out := rn.fresh
	rn.fresh = nil
	return out
}

// Block: the chain made block h. A block above the halt height means the halted chain goes on:
// leave the recovery and restart with the real consensus-key state.
func (rn *recoveryNode) Block(h int64) {
	rn.mu.Lock()
	defer rn.mu.Unlock()
	rn.last = time.Now()
	if rn.state == nil || h <= rn.state.HaltHeight || rn.state.Phase == sysvalset.PhaseApply || rn.stopping {
		return
	}
	rn.log.Warn("halt recovery: the halted chain made a block; recovery abandoned", "height", h, "halt_height", rn.state.HaltHeight)
	if err := sysvalset.UnlockRecovery(rn.home, rn.pvState); err != nil {
		rn.log.Error("halt recovery: unlock", "err", err)
		return
	}
	locked := rn.state.Phase == sysvalset.PhaseVote
	rn.state = nil
	if locked {
		rn.shutdown() // the running CometBFT still holds the locked state
	}
}

// shutdown asks the node to stop gracefully; its supervisor starts it again.
func (rn *recoveryNode) shutdown() {
	rn.stopping = true
	p, _ := os.FindProcess(os.Getpid())
	if err := p.Signal(syscall.SIGTERM); err != nil { // Windows: no SIGTERM
		go func() { time.Sleep(time.Second); os.Exit(0) }()
	}
}

func recoveryInsertCode(err error) uint32 {
	switch {
	case err == nil:
		return abci.CodeTypeOK
	case errors.Is(err, errNotVoting):
		return abci.CodeTypeRetry
	default:
		return 1
	}
}
