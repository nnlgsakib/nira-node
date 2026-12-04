// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.39;

import {ReentrancyGuardTransient} from "@openzeppelin/contracts/utils/ReentrancyGuardTransient.sol";
import {Sys, SystemBase, IStaking, IReserve} from "./System.sol";

/// @title RESERVE — reward pool (docs/spec/tokenomics.md)
/// Holds the 153 M genesis reserve; receives every fee (bridge sweep) and every slash. Releases
/// RELEASE_PPB of its free balance per epoch: 70% to committee members by blocks signed, 30% to
/// checkpoint attesters. Rewards accrue and are pulled with claim(). No mint, no burn.
contract SystemReserve is SystemBase, ReentrancyGuardTransient, IReserve {
    error ErrNothingToClaim();
    error ErrTransfer();

    event EpochSettled(uint32 indexed epoch, uint256 release, uint256 cPot, uint256 aPot, uint256 paid);
    event Claimed(uint64 indexed id, address indexed to, uint256 amount);

    mapping(uint64 => uint256) public accrued;
    uint256 public totalAccrued; // liability; balance >= totalAccrued (INV-TOKEN-2)
    uint256 public perCheckpoint; // attester budget per checkpoint, set at each settlement
    uint256 public attesterRemaining; // un-allocated attester pot of the current epoch

    /// Slashes (from STAKING) and donations. Fees arrive by bank transfer without calling code.
    receive() external payable {}

    /// Explorer batch read of claimable rewards.
    function accruedOf(uint64[] calldata ids) external view returns (uint256[] memory out) {
        out = new uint256[](ids.length);
        for (uint256 i; i < ids.length; ++i) {
            out[i] = accrued[ids[i]];
        }
    }

    function freeReserve() public view returns (uint256) {
        return address(this).balance - totalAccrued;
    }

    function settleEpoch(uint32 e, uint64[] calldata ids, uint32[] calldata counts) external onlyFrom(Sys.COMMITTEE) {
        uint256 release = freeReserve() * Sys.RELEASE_PPB / 1e9; // S2 round down
        uint256 cPot = release * Sys.COMMITTEE_SHARE_PCT / 100; // S3 round down
        uint256 aPot = release - cPot;
        uint256 total;
        for (uint256 i; i < counts.length; ++i) {
            total += counts[i];
        }
        uint256 paid;
        if (total != 0) {
            for (uint256 i; i < ids.length; ++i) {
                if (counts[i] == 0) continue;
                uint256 amt = cPot * counts[i] / total; // S4 round down, dust stays
                accrued[ids[i]] += amt;
                paid += amt;
            }
        }
        totalAccrued += paid; // S6
        perCheckpoint = aPot / Sys.CHECKPOINTS_PER_EPOCH; // S5
        attesterRemaining = aPot; // unspent budget of the previous epoch returns to the free pool
        emit EpochSettled(e, release, cPot, aPot, paid);
    }

    /// FINALITY reserves the budget of a checkpoint when opening it; never more than the epoch's pot.
    function allocateCheckpoint() external onlyFrom(Sys.FINALITY) returns (uint256 b) {
        b = perCheckpoint < attesterRemaining ? perCheckpoint : attesterRemaining;
        attesterRemaining -= b;
    }

    function payAttester(uint64 id, uint256 amount) external onlyFrom(Sys.FINALITY) {
        uint256 free = freeReserve();
        if (amount > free) amount = free; // never accrue more than the reserve holds
        accrued[id] += amount;
        totalAccrued += amount;
    }

    function claim(uint64 id) external nonReentrant {
        if (IStaking(Sys.STAKING).getValidator(id).operator != msg.sender) revert ErrNotAuthorized();
        uint256 amt = accrued[id];
        if (amt == 0) revert ErrNothingToClaim(); // C1
        accrued[id] = 0; // E1 before transfer
        totalAccrued -= amt;
        (bool ok,) = msg.sender.call{value: amt}("");
        if (!ok) revert ErrTransfer();
        emit Claimed(id, msg.sender, amt);
    }
}
