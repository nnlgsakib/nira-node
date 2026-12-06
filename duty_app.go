package nira

import (
	"errors"
	"math/big"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common"

	protov2 "google.golang.org/protobuf/proto"

	"github.com/cosmos/cosmos-sdk/client"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	"nira/duty"
)

// Zero-fee validator duties (ADR-0013). Duty txs live in their own pool next to the EVM mempool:
// CheckTx/InsertTx admit them, ReapTxs gossips them, PrepareProposal puts them first,
// ProcessProposal checks them, PreBlocker hands them to x/sysvalset, which runs them in BeginBlock.

func (app *NiraApp) dutyChainID() *big.Int { return new(big.Int).SetUint64(app.evmChainID) }

// setupDuties: the duty key is local (config/duty_key.json, guarded by data/duty_sign_state.json)
// unless app.toml sets [nira] duty-signer = "tcp://host:port" and duty-signer-id = "<signer p2p id>".
func (app *NiraApp) setupDuties(home, signerAddr, signerID string) {
	app.dutyPool = &duty.Pool{
		ChainID: app.dutyChainID(),
		Height:  app.LastBlockHeight,
		Check: func(d *duty.Duty) error {
			ctx, err := app.CreateQueryContext(0, false)
			if err != nil {
				return err
			}
			ctx = ctx.WithGasMeter(storetypes.NewInfiniteGasMeter())
			return app.SysValSetKeeper.RunDuty(ctx, app.SysValSetKeeper.GetParams(ctx), d, false)
		},
	}
	app.dutyRunner = &duty.Runner{
		NewSigner: func() (duty.Signer, error) { return duty.NewSigner(home, signerAddr, signerID, app.dutyChainID()) },
		ChainID:   app.dutyChainID(),
		Pool:      app.dutyPool,
		Log:       app.Logger().With("module", "nira-duty"),
		FinInterval: func() uint64 {
			ctx, err := app.CreateQueryContext(0, false)
			if err != nil {
				return 0
			}
			return uint64(app.SysValSetKeeper.GetParams(ctx).FinInterval)
		},
		View: func(to common.Address, a abi.ABI, method string, args ...any) ([]any, error) {
			return app.Explorer.View(to, a, method, args...)
		},
	}
}

// withoutDuties drops duty txs and recovery votes (never part of a block).
func withoutDuties(txs [][]byte) [][]byte {
	out := make([][]byte, 0, len(txs))
	for _, tx := range txs {
		if !duty.Is(tx) && !duty.IsRecoveryVote(tx) && !IsPresence(tx) {
			out = append(out, tx)
		}
	}
	return out
}

func (app *NiraApp) dutyCheckTx(next sdk.CheckTxHandler) sdk.CheckTxHandler {
	return func(run sdk.RunTx, req *abci.RequestCheckTx) (*abci.ResponseCheckTx, error) {
		if IsPresence(req.Tx) { // peer-to-peer only (InsertTx)
			return &abci.ResponseCheckTx{Code: 1, Codespace: "presence"}, nil
		}
		if duty.IsRecoveryVote(req.Tx) {
			if err := app.addRecoveryVote(req.Tx); err != nil {
				return &abci.ResponseCheckTx{Code: 1, Codespace: "recovery", Log: err.Error()}, nil
			}
			return &abci.ResponseCheckTx{Code: abci.CodeTypeOK}, nil
		}
		if !duty.Is(req.Tx) {
			return next(run, req)
		}
		if err := app.dutyPool.Add(req.Tx); err != nil {
			return &abci.ResponseCheckTx{Code: 1, Codespace: "duty", Log: err.Error()}, nil
		}
		return &abci.ResponseCheckTx{Code: abci.CodeTypeOK}, nil
	}
}

func (app *NiraApp) dutyInsertTx(next sdk.InsertTxHandler) sdk.InsertTxHandler {
	return func(req *abci.RequestInsertTx) (*abci.ResponseInsertTx, error) {
		if IsPresence(req.Tx) {
			if presence == nil {
				return &abci.ResponseInsertTx{Code: 1}, nil
			}
			return &abci.ResponseInsertTx{Code: presenceInsertCode(presence.add(req.Tx, app.keyRegistered))}, nil
		}
		if duty.IsRecoveryVote(req.Tx) {
			return &abci.ResponseInsertTx{Code: recoveryInsertCode(app.addRecoveryVote(req.Tx))}, nil
		}
		if !duty.Is(req.Tx) {
			return next(req)
		}
		switch err := app.dutyPool.Add(req.Tx); {
		case err == nil:
			return &abci.ResponseInsertTx{Code: abci.CodeTypeOK}, nil
		case errors.Is(err, duty.ErrFull):
			return &abci.ResponseInsertTx{Code: abci.CodeTypeRetry}, nil
		default:
			return &abci.ResponseInsertTx{Code: 1}, nil
		}
	}
}

// ponytail: duties are reaped without counting them against req.MaxBytes (each is < 700 bytes,
// at most a few per validator per checkpoint); count them if gossip batches ever get tight.
func (app *NiraApp) dutyReapTxs(next sdk.ReapTxsHandler) sdk.ReapTxsHandler {
	return func(req *abci.RequestReapTxs) (*abci.ResponseReapTxs, error) {
		res, err := next(req)
		if err != nil {
			return nil, err
		}
		res.Txs = append(app.dutyPool.Reap(), res.Txs...)
		if presence != nil {
			res.Txs = append(presence.reap(), res.Txs...)
		}
		if app.recovery != nil {
			res.Txs = append(app.recovery.Reap(), res.Txs...)
		}
		return res, nil
	}
}

// dutyPrepare puts pending duties first, using at most a quarter of the block's bytes.
func (app *NiraApp) dutyPrepare(next sdk.PrepareProposalHandler) sdk.PrepareProposalHandler {
	return func(ctx sdk.Context, req *abci.RequestPrepareProposal) (*abci.ResponsePrepareProposal, error) {
		duties, size := app.dutyPool.Select(req.Height, req.MaxTxBytes/4)
		r := *req
		r.MaxTxBytes -= size
		r.Txs = withoutDuties(req.Txs)
		res, err := next(ctx, &r)
		if err != nil {
			return nil, err
		}
		res.Txs = append(duties, res.Txs...)
		return res, nil
	}
}

// dutyProcess rejects a proposal whose duty txs break duty.ForBlock (bad format or signature,
// expired, duplicate, too many); the rest goes to the normal handler.
func (app *NiraApp) dutyProcess(next sdk.ProcessProposalHandler) sdk.ProcessProposalHandler {
	return func(ctx sdk.Context, req *abci.RequestProcessProposal) (*abci.ResponseProcessProposal, error) {
		if _, ok := duty.ForBlock(req.Txs, req.Height, app.dutyChainID()); !ok {
			return &abci.ResponseProcessProposal{Status: abci.ResponseProcessProposal_REJECT}, nil
		}
		for _, tx := range req.Txs {
			if duty.IsRecoveryVote(tx) || IsPresence(tx) {
				return &abci.ResponseProcessProposal{Status: abci.ResponseProcessProposal_REJECT}, nil
			}
		}
		r := *req
		r.Txs = withoutDuties(req.Txs)
		return next(ctx, &r)
	}
}

// FinalizeBlock: baseapp cannot decode duty txs, so their results are replaced with a
// deterministic "duty" result (they ran in BeginBlock); then the pool forgets them.
func (app *NiraApp) FinalizeBlock(req *abci.RequestFinalizeBlock) (*abci.ResponseFinalizeBlock, error) {
	res, err := app.BaseApp.FinalizeBlock(req)
	if err != nil {
		return res, err
	}
	for i, tx := range req.Txs {
		if duty.Is(tx) && i < len(res.TxResults) {
			res.TxResults[i] = &abci.ExecTxResult{Code: abci.CodeTypeOK, Codespace: "duty", Log: "validator duty"}
		}
	}
	if app.dutyPool != nil {
		d, _ := duty.ForBlock(req.Txs, req.Height, app.dutyChainID())
		app.dutyPool.Update(req.Height, d)
	}
	if app.recovery != nil {
		app.recovery.Block(req.Height)
	}
	if app.keyWatch != nil {
		app.keyWatch.Block(req)
	}
	return res, nil
}

func (app *NiraApp) addRecoveryVote(tx []byte) error {
	if app.recovery == nil {
		return errNotVoting
	}
	return app.recovery.Add(tx)
}

func (app *NiraApp) PreBlocker(ctx sdk.Context, req *abci.RequestFinalizeBlock) (*sdk.ResponsePreBlock, error) {
	app.applyForks(ctx)
	d, _ := duty.ForBlock(req.Txs, req.Height, app.dutyChainID())
	app.SysValSetKeeper.SetBlockDuties(d)
	return app.ModuleManager.PreBlock(ctx)
}

// DutyAwareTxConfig lets client-side readers (EVM indexer, JSON-RPC, CLI) decode duty txs as an
// empty non-EVM tx, so they skip them quietly instead of logging decode errors.
func DutyAwareTxConfig(c client.TxConfig) client.TxConfig { return dutyAwareTxConfig{c} }

type dutyAwareTxConfig struct{ client.TxConfig }

func (c dutyAwareTxConfig) TxDecoder() sdk.TxDecoder {
	dec := c.TxConfig.TxDecoder()
	return func(bz []byte) (sdk.Tx, error) {
		if duty.Is(bz) {
			return dutyTx{}, nil
		}
		return dec(bz)
	}
}

type dutyTx struct{}

func (dutyTx) GetMsgs() []sdk.Msg                    { return nil }
func (dutyTx) GetMsgsV2() ([]protov2.Message, error) { return nil, nil }
