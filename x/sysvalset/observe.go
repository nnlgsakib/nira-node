package sysvalset

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core"
	ethtypes "github.com/ethereum/go-ethereum/core/types"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"

	"cosmossdk.io/log/v2"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"nira/duty"
	"nira/sysabi"
)

// Observability only: nothing here feeds back into state, so logs and metrics can never
// affect consensus. Logs use module "nira" (filter: --log_level "nira:info,*:warn").
// Metrics register on the default Prometheus registry, which CometBFT serves on
// instrumentation.prometheus_listen_addr (default :26660/metrics).

var (
	mEpoch        = promauto.NewGauge(prometheus.GaugeOpts{Namespace: "nira", Name: "epoch", Help: "Contract epoch (COMMITTEE.currentEpoch) after the last transition"})
	mCommittee    = promauto.NewGauge(prometheus.GaugeOpts{Namespace: "nira", Name: "committee_size", Help: "CometBFT validators (seated committee)"})
	mSigners      = promauto.NewGauge(prometheus.GaugeOpts{Namespace: "nira", Name: "last_commit_signers", Help: "Validators that signed the previous block"})
	mEpochSeconds = promauto.NewGauge(prometheus.GaugeOpts{Namespace: "nira", Name: "epoch_transition_seconds", Help: "Wall time of the last epoch transition system call"})
	mEpochGas     = promauto.NewGauge(prometheus.GaugeOpts{Namespace: "nira", Name: "epoch_transition_gas", Help: "Gas used by the last onEpochEnd"})
	mBlockGas     = promauto.NewGauge(prometheus.GaugeOpts{Namespace: "nira", Name: "record_signers_gas", Help: "Gas used by the last recordSigners"})
	mEvicted      = promauto.NewCounter(prometheus.CounterOpts{Namespace: "nira", Name: "committee_evictions_total", Help: "Committee members replaced mid-epoch after missing EVICT_AFTER blocks"})
	mFinalized    = promauto.NewGauge(prometheus.GaugeOpts{Namespace: "nira", Name: "last_finalized_checkpoint", Help: "Height of the newest finalized checkpoint"})
	mCheckpoint   = promauto.NewGauge(prometheus.GaugeOpts{Namespace: "nira", Name: "last_opened_checkpoint", Help: "Height of the newest opened checkpoint"})
	mCallFailures = promauto.NewCounterVec(prometheus.CounterOpts{Namespace: "nira", Name: "system_call_failures_total", Help: "Failed bridge system calls"}, []string{"call"})
	mEvents       = promauto.NewCounterVec(prometheus.CounterOpts{Namespace: "nira", Name: "contract_events_total", Help: "System-contract events emitted"}, []string{"contract", "event"})
	mSlashed      = promauto.NewCounterVec(prometheus.CounterOpts{Namespace: "nira", Name: "slashed_nira_total", Help: "NIRA slashed to the reserve"}, []string{"kind"})
	mValUpdates   = promauto.NewCounterVec(prometheus.CounterOpts{Namespace: "nira", Name: "validator_updates_total", Help: "CometBFT validator set changes"}, []string{"change"})
	mDuties       = promauto.NewCounterVec(prometheus.CounterOpts{Namespace: "nira", Name: "duties_total", Help: "Duty txs executed in blocks"}, []string{"call", "result"})
	slashKinds    = []string{"double_sign", "double_attest", "downtime", "no_reveal", "inactivity"}
	weiPerNira    = new(big.Float).SetFloat64(1e18)
)

func logger(ctx sdk.Context) log.Logger { return ctx.Logger().With("module", "nira") }

// final reports whether ctx is block execution (not CheckTx, simulation or an eth_call).
func final(ctx sdk.Context) bool { return ctx.ExecMode() == sdk.ExecModeFinalize }

// observeLogs logs and counts every system-contract event in logs. source: "system" or a tx hash.
func observeLogs(ctx sdk.Context, source string, logs []*ethtypes.Log) {
	if !final(ctx) {
		return
	}
	l := logger(ctx)
	for _, lg := range logs {
		c, ok := sysabi.ByAddress[lg.Address]
		if !ok || len(lg.Topics) == 0 {
			continue
		}
		ev, err := c.ABI.EventByID(lg.Topics[0])
		if err != nil {
			continue
		}
		fields := map[string]any{}
		if len(lg.Data) > 0 {
			if err := ev.Inputs.UnpackIntoMap(fields, lg.Data); err != nil {
				continue
			}
		}
		var indexed []string
		for _, in := range ev.Inputs {
			if in.Indexed {
				indexed = append(indexed, in.Name)
			}
		}
		for i, name := range indexed {
			if i+1 < len(lg.Topics) {
				fields[name] = new(big.Int).SetBytes(lg.Topics[i+1].Bytes())
			}
		}
		mEvents.WithLabelValues(c.Name, ev.Name).Inc()
		sum.events[ev.Name]++
		kv := []any{"contract", c.Name, "event", ev.Name, "height", ctx.BlockHeight(), "source", source}
		for _, in := range ev.Inputs {
			kv = append(kv, in.Name, fmtValue(fields[in.Name]))
		}
		switch ev.Name {
		case "Slashed":
			if k, ok := fields["kind"].(uint8); ok && int(k) < len(slashKinds) {
				if amt, ok := fields["amount"].(*big.Int); ok {
					f, _ := new(big.Float).Quo(new(big.Float).SetInt(amt), weiPerNira).Float64()
					mSlashed.WithLabelValues(slashKinds[k]).Add(f)
				}
			}
			l.Warn("validator slashed", kv...)
		case "Jailed", "RandomnessDegraded", "CommitteeUnderfilled", "DoubleAttestSlashed":
			l.Warn("consensus event", kv...)
		case "CheckpointFinalized":
			if h, ok := fields["height"].(*big.Int); ok {
				mFinalized.Set(float64(h.Uint64()))
				sum.finalized = h.Uint64()
			}
			l.Info("checkpoint finalized", kv...)
		case "CheckpointOpened":
			if h, ok := fields["height"].(*big.Int); ok {
				mCheckpoint.Set(float64(h.Uint64()))
			}
			l.Info("checkpoint opened", kv...)
		case "Attested", "Ready", "Committed", "Revealed":
			l.Debug("consensus event", kv...) // one per validator per epoch/checkpoint: debug only
		default:
			l.Info("consensus event", kv...)
		}
	}
}

func fmtValue(v any) any {
	switch x := v.(type) {
	case [32]byte:
		return "0x" + hex.EncodeToString(x[:])
	case common.Address:
		return x.Hex()
	case *big.Int:
		return x.String()
	case []uint64:
		return fmt.Sprint(x)
	}
	return v
}

// PostTxProcessing (x/vm EvmHooks) observes system-contract events from user transactions
// (register, attest, reveal, claim ...). Never returns an error: it must not revert a tx.
func (k *Keeper) PostTxProcessing(ctx sdk.Context, _ common.Address, _ core.Message, receipt *ethtypes.Receipt) error {
	if receipt != nil {
		observeLogs(ctx, receipt.TxHash.Hex(), receipt.Logs)
	}
	return nil
}

func observeFailure(call string) { mCallFailures.WithLabelValues(call).Inc() }

func observeEpoch(ctx sdk.Context, epoch uint64, gas uint64, took time.Duration, size int, added, removed int) {
	mEpochSeconds.Set(took.Seconds())
	mEpochGas.Set(float64(gas))
	mCommittee.Set(float64(size))
	mEpoch.Set(float64(epoch))
	mValUpdates.WithLabelValues("added").Add(float64(added))
	mValUpdates.WithLabelValues("removed").Add(float64(removed))
	if final(ctx) {
		logger(ctx).Info("epoch transition", "height", ctx.BlockHeight(), "epoch", epoch, "committee", size,
			"added", added, "removed", removed, "gas", gas, "took", took.Round(time.Microsecond).String())
	}
}

func observeDuty(ctx sdk.Context, d *duty.Duty, err error) {
	if !final(ctx) {
		return
	}
	call := "unknown"
	if c, ok := sysabi.ByAddress[d.To]; ok {
		if m, e := c.ABI.MethodById(d.Data); e == nil {
			call = m.Name
		}
	}
	if err != nil {
		sum.dutyFailed++
		mDuties.WithLabelValues(call, "failed").Inc()
		logger(ctx).Debug("duty failed", "call", call, "signer", d.Signer, "err", err)
		return
	}
	sum.duties++
	mDuties.WithLabelValues(call, "ok").Inc()
}

// sum collects one block's consensus activity for the per-block "nira block" log line.
// Observability only (FinalizeBlock is sequential); finalized survives across blocks.
var sum = blockSummary{events: map[string]int{}}

type blockSummary struct {
	events             map[string]int
	signed, voters     int
	duties, dutyFailed int
	finalized          uint64
}

func beginSummary(signed, voters int) {
	clear(sum.events)
	sum.signed, sum.voters, sum.duties, sum.dutyFailed = signed, voters, 0, 0
}

// logBlock: one INF line per block, e.g.
// nira block height=143 epoch=2 signed=7/7 committee=7 duties=3 attested=3 committed=0 revealed=0 ready=1 finalized=120
func logBlock(ctx sdk.Context, p Params, committee int) {
	if !final(ctx) || ctx.BlockHeight() < 1 {
		return
	}
	kv := []any{"height", ctx.BlockHeight(), "epoch", (ctx.BlockHeight() - 1) / p.EpochLength,
		"signed", fmt.Sprintf("%d/%d", sum.signed, sum.voters), "committee", committee,
		"duties", sum.duties, "attested", sum.events["Attested"], "committed", sum.events["Committed"],
		"revealed", sum.events["Revealed"], "ready", sum.events["Ready"], "finalized", sum.finalized}
	if sum.dutyFailed > 0 {
		kv = append(kv, "duties_failed", sum.dutyFailed)
	}
	logger(ctx).Info("nira block", kv...)
}

// emitSystemTx records a consensus-level EVM call as a FinalizeBlock event for JSON-RPC
// (sysabi.SystemTx). Events are not part of the app hash: this changes no state.
func emitSystemTx(ctx sdk.Context, from, to common.Address, input []byte, gasUsed uint64, logs []*ethtypes.Log, calls []sysabi.SystemCall) {
	tx := sysabi.SystemTx{From: from, To: to, Input: input, GasUsed: hexutil.Uint64(gasUsed), Logs: make([]sysabi.SystemLog, len(logs)), Calls: calls}
	for i, l := range logs {
		tx.Logs[i] = sysabi.SystemLog{Address: l.Address, Topics: l.Topics, Data: l.Data}
	}
	bz, _ := json.Marshal(tx)
	ctx.EventManager().EmitEvent(sdk.NewEvent(sysabi.EventSystemTx, sdk.NewAttribute("tx", string(bz))))
}
