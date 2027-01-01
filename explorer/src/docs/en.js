export const englishDocs = [
  {
    id: 'docs-home',
    title: 'Introduction',
    summary: 'FrostBit is a layer-one blockchain for spot trading, perpetual futures, and cross-chain asset custody.',
    sections: [
      {
        heading: 'What FrostBit is for',
        body: 'Traders sign orders with their wallets. FrostBit matches and settles those orders on-chain, so every validating node can independently calculate execution prices and balance changes using the same public rules.',
      },
      {
        heading: 'Key features',
        bullets: [
          '**Working toward fully decentralized asset custody.** For vaults with automatic rotation, the protocol selects FROST committee members from active node miners who meet the staking requirements. At the end of each term, the protocol reviews the candidates, and current members can serve another term. Each vault withdrawal requires both a threshold signature from the committee and a signature from an independent Guardian on the same payment. Neither can move the funds alone. Witnesses who have posted stake verify deposits. Participants can challenge a result during public review. A challenge that meets the funding threshold can go to arbitration. [Deposit process](#docs_center/deposit-flow) · [Vault signing](#docs_center/vault-signing)',
          '**Designed for high TPS.** To process more transactions per second during bursts of orders and cancellations, nodes cache open orders by price. The matching engine can read these orders directly, cutting down on repeated database lookups.',
          '**On-chain order book matching.** Both [spot markets](#docs_center/spot-trading) and [perpetual futures](#docs_center/futures-trading) use limit order books. A buy order matches the lowest available ask first, and a sell order matches the highest bid first. Each fill updates the order and its corresponding balance or margin together.',
          '**Protocol-native sandwich arbitrage and FB staking competition.** FrostBit pairs stake-weighted VRF block selection with a built-in, proposer-local sandwich and arbitrage engine. Winning a block proposal lets a miner legally capture in-block spot and perpetual spreads while keeping public transaction order intact—turning trading activity into a direct incentive for miners to accumulate and stake more FB. [Economic Model](#docs_center/economic-model) · [Sandwich Bot and Arbitrage](#docs_center/node-mining-sandwich-arbitrage)',
        ],
      },
      {
        heading: 'Vision',
        body: 'Explore the possibility of a fully decentralized exchange.',
      },
    ],
  },
  {
    id: 'economic-model',
    title: 'Economic Model',
    summary: 'FrostBit rewards people who verify deposits, correct errors, bring traders to the market, and maintain consensus. Each role has a different source of income and a different cost when things go wrong.',
    sections: [
      {
        heading: 'Witness and deposit reporting rewards',
        body: 'A deposit submitter prepays a witness fee in FB for staked witnesses to check the external transaction. At settlement, eligible participants whose votes agree with the final decision share the fee equally. Each address counts once even if it served in several roles. An incorrect vote in a disputed case can cost a participant the collateral reserved for that case.',
        bullets: [
          'On chain 51025, a new request requires a witness fee of at least 0.01 FB and a separate 10 FB bond from the submitter. A final PASS returns the bond. A final FAIL burns it.',
          'On chain 51025, a successful deposit also pays two rewards in the deposited asset. Each equals one ten-thousandth of the gross deposit, rounded down to the smallest unit. One goes to the submitter. Eligible PASS voters share the other. The recipient receives the remaining net amount. [Deposit process](#docs_center/deposit-flow)',
        ],
      },
      {
        heading: 'Challenge rewards and arbitration',
        body: 'People who identify a mistake in a published finding can pool funds for a challenge and earn a share of the penalties if they overturn it. Each contribution must be at least 10 FB. Opening a case requires 10% of the original witnesses’ total reserved collateral for that case, rounded up, with a minimum of 10 FB. If the review period ends below the threshold, everyone gets their contribution back.',
        bullets: [
          'If arbitration overturns the original finding, contributors get their principal back. Eligible contributors divide 45% of the penalties actually collected in proportion to their contributions. Eligible original witnesses and ordinary arbitrators who voted correctly share another 45% equally by address. The remaining 10% is burned.',
          'If the original finding stands, contributors lose their principal. Their contributions and any penalties collected go in equal shares to eligible participants on the opposing side. A share with no eligible recipients is burned. Final-panel members may qualify for the witness fee but receive no share of penalties or losing contributions. [Challenge and slashing rules](#docs_center/witness-mining-rewards-risk)',
        ],
      },
      {
        heading: 'Withdrawal broadcasting rewards',
        body: 'On networks that use the SchnorrVault batch withdrawal contract, the broadcaster pays the external network fee to submit a batch signed by both the committee and the independent Guardian. Once the contract accepts the batch, it sets aside one ten-thousandth of each gross withdrawal, rounded up to the smallest unit of the withdrawn asset. The submitting address can claim those rewards later. Its net earnings depend on the external execution costs it pays. On FrostBit itself, successful FROST withdrawal claims and signature submissions each receive a refund of their runtime fee. [Withdrawal process](#docs_center/withdraw-flow)',
      },
      {
        heading: 'Referral rewards and market making',
        body: 'A referrer earns a rebate when a trader they referred pays a perpetual taker trading fee on a fill. Based on the 0.05% full taker fee before discounts, the trader saves 10% (pays 0.045%), the referrer earns 20% (0.01%), the counterparty maker earns floor(FullFee * 3 / 5) (about 0.03%), and the insurance fund receives the remainder (about 0.005%). Without a referrer, the taker pays 0.05%: about 0.03% goes to the counterparty maker and about 0.02% goes to the insurance fund.',
        bullets: [
          'Perpetual makers pay 0% trading fee and earn a 0.03% maker rebate paid directly from the taker’s 0.05% fee. Spot trading also charges makers 0% and splits the 0.05% taker fee into 0.04% maker rebate and 0.01% block proposer reward. A market maker can earn both rebates and spread on completed trades, while still bearing inventory and adverse-selection risk. [Fees and rebates](#docs_center/fees-rebates)',
        ],
      },
      {
        heading: 'Consensus rewards',
        body: 'Node miners lock stake, run nodes, and participate in consensus. When a block becomes final, the protocol pools its newly issued base reward in FB, determined by block height, with its distributable runtime fees. Starting at mainnet #245,000 (previously 50%/50%), 10% goes to the proposer and 90% is shared equally by the other eligible active miners, with any rounding remainder going to the proposer (slashing dividends follow the same rule). If no other miner qualifies, the proposer receives the full amount. See [Token Allocation](#docs_center/token-allocation) for supply caps and emission schedules.',
        bullets: [
          'Rewards go to the miner’s registered reward address. The proposer also receives the 0.01% proposer share of spot trading fees (taker fee minus maker rebate, at least 1 min-unit whenever taker fee > 0) in the assets collected. Miners pay for hardware, bandwidth, and operations, and prolonged downtime can put their stake at risk. [Consensus and block rewards](#docs_center/node-mining-consensus-rewards)',
        ],
      },
      {
        heading: 'Sandwich bots, arbitrage income, and FB staking competition',
        body: 'FrostBit intentionally builds a local sandwich and arbitrage bot directly into the node as a core economic flywheel to attract miners to hold and stake FB. Block proposal eligibility is weighted by each active miner’s FB stake via VRF (capped at a 20% effective stake share per miner): the more FB a miner stakes, the more frequently it wins proposals and captures in-block spreads. Using its own capital in a separate arbitrage account, the proposer trades crossed quotes or closed post-prefix routes in spot and perpetual books while preserving the relative order of all public transactions.',
        bullets: [
          'Safe simulation and fallback: the proposer includes the strategy only if full-block VM preflight proves that every private leg fills completely against its intended makers and meets the net return threshold. Otherwise it falls back cleanly to the ordinary block.',
          'Independent settlement and cost accounting: once the block finalizes, spread profits go directly to the separate arbitrage account, with no extra protocol rewards. When calculating net profit, include both trading fees and the FB runtime fee spent on each arbitrage transaction.',
          'For the full stake-weight formula, execution rules, safety boundaries, and node setup steps, see [Sandwich Bot and Arbitrage](#docs_center/node-mining-sandwich-arbitrage).',
        ],
      },
    ],
  },
  {
    id: 'token-allocation',
    title: 'Token Allocation',
    summary: 'FB has a fixed hard cap of 200,000,000 tokens: 150,000,000 minted at genesis and 50,000,000 emitted through node mining. With zero VC or private-sale discounts, 92% flows to the market and community via a transparent tiered orderbook launch, low-inflation mining, and a cold-start incentive pool.',
    params: [
      { name: 'Maximum supply', value: '200,000,000 FB (8 decimals, hard cap with no perpetual tail emission)' },
      { name: 'Tiered orderbook launch', value: '129,000,000 FB (64.5%), released transparently in price tiers on the on-chain FB/ETH.DAI spot order book' },
      { name: 'Node mining emission', value: '50,000,000 FB (25.0%), starting at 1 FB/block and halving every 25,000,000 blocks (~4 years) with a hard cumulative cap' },
      { name: 'Team reserve', value: '16,000,000 FB (8.0%), held across 16 public addresses' },
      { name: 'Ecosystem cold-start pool', value: '5,000,000 FB (2.5%), performance-based funding for weekly depth pools, early node stake grants, bug bounties, and trading contests' },
    ],
    sections: [
      {
        heading: 'Allocation overview',
        body: '| Bucket | Amount (FB) | Share | Release and custody |\n| --- | --- | --- | --- |\n| Tiered orderbook launch | 129,000,000 | 64.5% | Held in a public treasury address and offered in staged price tiers on `FB/ETH.DAI` with no private or VC discount |\n| Node mining emission | 50,000,000 | 25.0% | Emitted by block height: starts at `1 FB/block`, halves every `25,000,000` blocks, strictly capped at 50,000,000 FB |\n| Team reserve | 16,000,000 | 8.0% | Held across 16 public addresses, verifiable on-chain |\n| Ecosystem cold-start pool | 5,000,000 | 2.5% | Public address disbursed strictly by measurable contribution for cold-start incentives, node grants, and security bounties |',
        bullets: [
          'The 150,000,000 FB genesis supply (75%) is separated across publicly labeled pools: the orderbook launch pool (64.5%), the team reserve (8.0%, 16 public addresses), and the ecosystem cold-start pool (2.5%), all verifiable in the Explorer.',
          'Long-term protocol maker rebates (0.04% spot, 0.03% perpetual) and perpetual referral rebates (20%) are funded atomically from live taker trading fees—they mint zero new FB and do not draw down the 2.5% cold-start pool. [Economic Model](#docs_center/economic-model)',
        ],
      },
      {
        heading: 'Low-inflation mining schedule',
        body: 'Because FrostBit secures consensus via PoS and FROST threshold custody, block issuance is intentionally bounded at 25% of total supply (50,000,000 FB) to prevent perpetual zero-cost sell pressure.',
        bullets: [
          'At a nominal 5 seconds per block, issuance halves every 25,000,000 blocks (~3.96 years): starting at 1 FB/block, epoch 1 emits 25,000,000 FB, epoch 2 emits 12,500,000 FB, and epoch 3 emits 6,250,000 FB, converging strictly to the 50,000,000 FB cap.',
          'First-epoch network issuance is about 17,280 FB per day (~3.15% annualized inflation relative to max supply), with no permanent minimum tail reward and an explicit cumulative mining cap.',
          'As trading volume scales, miner income transitions toward the 0.01% spot taker fee share and runtime fees, while protocol burns (such as forfeited invalid deposit bonds and arbitration burn shares) offset supply. [Consensus, Blocks, and Rewards](#docs_center/node-mining-consensus-rewards)',
        ],
      },
      {
        heading: 'Tiered orderbook fair-launch schedule',
        body: 'The orderbook launch settles in `ETH.DAI` across 10 ascending price tiers on the on-chain `FB/ETH.DAI` spot order book, filling organically with market demand (`$` values below are denominated in `ETH.DAI`).\n\n| Tier | Price | FDV | Amount(FB) | Share | Proceeds | Cumulative |\n| --- | --- | --- | --- | --- | --- | --- |\n| 1 | $0.02 | $4M | 1,000,000 | 0.50% | $20,000 | $20,000 |\n| 2 | $0.04 | $8M | 1,500,000 | 0.75% | $60,000 | $80,000 |\n| 3 | $0.08 | $16M | 1,500,000 | 0.75% | $120,000 | $200,000 |\n| 4 | $0.15 | $30M | 3,000,000 | 1.50% | $450,000 | $650,000 |\n| 5 | $0.25 | $50M | 5,000,000 | 2.50% | $1,250,000 | $1,900,000 |\n| 6 | $0.40 | $80M | 7,000,000 | 3.50% | $2,800,000 | $4,700,000 |\n| 7 | $0.60 | $120M | 20,000,000 | 10.00% | $12,000,000 | $16,700,000 |\n| 8 | $0.80 | $160M | 25,000,000 | 12.50% | $20,000,000 | $36,700,000 |\n| 9 | $1.00 | $200M | 30,000,000 | 15.00% | $30,000,000 | $66,700,000 |\n| 10 | $1.20 | $240M | 35,000,000 | 17.50% | $42,000,000 | $108,700,000 |',
        bullets: [
          'Strict cap on low-cost supply: only 4,000,000 FB (2.0% of total supply) is offered below $0.10, and 19,000,000 FB (9.5%) below $0.50; the remaining 110,000,000 FB (55.0%) sits between $0.60 and $1.20.',
        ],
      },
      {
        heading: 'Cold-start pool and team reserve',
        bullets: [
          'The 5,000,000 FB (2.5%) cold-start pool avoids indiscriminate free airdrops and funds targeted 32 FB starter grants for early community nodes, weekly orderbook depth pools, public security/stress-test bounties, and early trading competitions.',
          'The 16,000,000 FB (8.0%) team reserve is held across 16 public addresses with no lockup, with all balances and movements publicly traceable in the Explorer.',
        ],
      },
    ],
  },
  {
    id: 'parameter-cheatsheet',
    title: 'Parameter Cheat Sheet',
    summary: 'Frequently used thresholds, rates, and intervals. If a value shown in the product differs, the current transaction confirmation and live network value take precedence.',
    params: [
      { name: 'Minimum stake', value: '32 FB for node-mining or witness-mining admission' },
      { name: 'Rent-free threshold', value: 'At least 10 nominal FB, or any one of the 15 genesis assets meeting its fixed quantity threshold (about 10 USD when defined)' },
      { name: 'Rent rate', value: '100 minimum FB units per block, about 0.000001 FB' },
      { name: 'Activation fee', value: '0.01 FB when a non-FB transfer leaves the recipient below every rent exemption threshold with zero nominal FB' },
      { name: 'Spot trading fees', value: 'Taker 0.05% (0.04% maker rebate + 0.01% proposer) and maker 0%' },
      { name: 'Futures trading fees', value: 'Taker 0.05% (0.03% maker rebate + remainder to referral/insurance) and maker 0%' },
      { name: 'Futures referrals', value: 'Referrer 20% and referee 10% of Full Fee' },
      { name: 'Maximum leverage', value: '100x' },
      { name: 'Maint. margin', value: '50 bps = 0.5%' },
      { name: 'Funding-rate cap', value: '±75 bps, or ±0.75% per settlement' },
      { name: 'Funding interval', value: '10 blocks by default; the live value takes precedence' },
      { name: 'Active miner offline grace', value: '17,280 blocks from the first height with sufficient offline evidence' },
      { name: 'Vault committee term', value: '120,960 blocks (about 7 days at 5 seconds per block)' },
      { name: 'Original witness PASS evidence depth K', value: 'BTC: 2 blocks (automated witnesses use tip - 1 as the reference block, requiring at least 3 confirmations before voting PASS); ETH / BNB / Base / Arbitrum: 64 blocks; TRON: 20 blocks' },
      { name: 'Original witness selection and voting', value: '6-block forward-beacon delay mixing 3 future block hashes; defaults to 20 initial witnesses (minimum 4 to start), 60% consensus threshold, 10-block voting period, and 1-block post-threshold grace period (live network config takes precedence)' },
      { name: 'Deposit public challenge period', value: '300 blocks by default (use the request detail deadline height)' },
      { name: 'Witness case collateral and exit lock', value: '10 FB per original witness per case, at least 10 FB per ordinary arbitrator per case, and no additional bond for the final court; 50-block exit lock by default with all open cases cleared' },
      { name: 'Arbitration rounds and final court', value: '10,000 blocks per round for three-round ordinary arbitration (4 / 8 / 16 members and 75% threshold by default) and the fixed final court; the final court freezes the 4 highest-staked eligible witnesses and requires at least 3 matching votes in the same round (live network config takes precedence)' },
      { name: 'Challenge funding', value: 'At least 10 FB per contribution; admission requires max(10 FB, 10% of this case’s original witness reserves)' },
      { name: '51025 deposit request', value: 'Prepay at least 0.01 FB in witness fees; the submitter separately locks a 10 FB bond, returned on final PASS and forfeited on final FAIL' },
      { name: '51025 successful deposit rewards', value: 'The request submitter and eligible PASS witnesses each receive 0.01% of gross; the receiver gets the remainder' },
    ],
    sections: [
      { heading: 'Units', bullets: ['1 bp (basis point) equals 0.01%.', 'A block is an on-chain unit, not a fixed number of seconds.', 'Full Fee means the fee before discounts or rebates.'] },
      { heading: 'How to use these values', body: 'Use this page for planning. Before submitting an action, verify the confirmation dialog, order details, position page, and cross-chain status page.' },
    ],
  },
  {
    id: 'first-use',
    title: 'First Use: Complete Your First Operation',
    summary: 'Connect a wallet, prepare fees, submit one operation, and verify the final result. Start with a DEX transfer or spot order before using cross-chain or perpetual features.',
    params: [
      { name: 'DEX identity', value: 'Your 0x… address in MetaMask / OKX Wallet' },
      { name: 'Two fee balances', value: 'FB for DEX transactions; the external network currency or resources for external transactions' },
      { name: 'Completion check', value: 'A successful final receipt and the expected balance, order, or deposit record' },
    ],
    sections: [
      {
        heading: '1. Connect your DEX wallet',
        bullets: [
          'Install MetaMask or OKX Wallet from the official extension store, create or restore your account, and keep your backup private. See [Wallet](#docs_center/wallet-setup) for one-click connection and manual network settings.',
          'Open [frostbit.io](https://frostbit.io), click the wallet icon in the top-right corner, and choose MetaMask or OKX Wallet. Verify the site, FrostBit (51025) mainnet, and 0x… account before approving (the page automatically prompts to add and switch to mainnet).',
          'The connected MetaMask or OKX account signs FrostBit transactions. Use a wallet on the corresponding external network to pay for a deposit or claim a withdrawal.',
        ],
      },
      {
        heading: '2. Prepare FB and the asset you need',
        bullets: [
          'Receive FB from an existing DEX account at your 0x… address, or use the optional FB purchase box on the deposit page when enabled, then check the available balance in Account Center. External ETH, TRX, or stablecoins cannot pay DEX runtime fees.',
          'Keep enough available FB for the displayed runtime fee. Account rent can also apply; see Account Rent for exemptions and renewal behavior.',
          'To bring in an external asset, open Bridge → Deposit and follow Deposit Flow. An external payment must reach final DEX credit before its balance can fund an order.',
        ],
      },
      {
        heading: '3. Read a spot limit order',
        bullets: [
          'Open the spot market under Spot / Futures. Select an available pair whose quote asset you hold. For BTC / ETH.USDT, price is ETH.USDT per BTC and quantity is BTC.',
          'Illustrative numbers only: a price of 50,000 and a buy quantity of 0.001 give a notional amount of 50 ETH.USDT. Review trading fees and the FB runtime fee separately. This is not a live quote or a suggested order.',
          'Check side, quantity, and fees, sign in the connected MetaMask or OKX wallet, and inspect the transaction and order. An unfilled order locks funds; a partial fill affects only the executed portion, and you can cancel the remaining order.',
        ],
      },
      {
        heading: '4. Save evidence and verify the result',
        bullets: [
          'Save the DEX transaction ID. For cross-chain operations, also save the external deposit hash or withdrawal ID. A connected wallet, signature, or submission acknowledgement is not final success.',
          'For orders, check filled and remaining quantity. For deposits, check final DEX credit. For account-chain withdrawals, check successful Vault execution and the external-chain record.',
          'If status is uncertain, inspect the original record first. Retry after confirming failure or that nothing was submitted, so you do not pay or place an order twice.',
        ],
      },
    ],
  },
  {
    id: 'wallet-setup',
    title: 'Wallet Setup & Connection',
    summary: 'The FrostBit mainnet (Chain ID 51025) wallet RPC is live. Connect directly on frostbit.io with MetaMask or OKX Wallet to add and switch networks automatically, or configure manually using the table below.',
    params: [
      { name: 'Network name', value: 'FrostBit' },
      { name: 'RPC URL', value: '`https://frostbit.io/rpc` (live)' },
      { name: 'Chain ID', value: '`51025` (hex `0xc751`)' },
      { name: 'Native currency symbol', value: '`FB`' },
      { name: 'Block explorer URL', value: '[https://frostbit.io](https://frostbit.io)' },
    ],
    sections: [
      {
        heading: 'One-click connect on frostbit.io (Recommended)',
        body: '1. Unlock MetaMask or OKX Wallet and select your target `0x…` account.\n2. Open [https://frostbit.io](https://frostbit.io), click the wallet icon in the top-right corner, and choose **MetaMask** or **OKX Wallet** (EIP-6963 targets the selected extension directly even if multiple wallets are installed).\n3. Approve the account connection and confirm adding/switching to **FrostBit (`51025`)**. Once connected, you can view your FB balance and send transfers directly from the wallet or via the web UI.',
      },
      {
        heading: 'MetaMask browser extension',
        body: 'For manual setup or fixing an older `51025` network entry:\n1. Unlock MetaMask. Open the network selector at the top left (or Tokens → All networks → Manage networks) and choose Add a custom network.\n2. Enter the network name, RPC URL (`https://frostbit.io/rpc`), decimal chain ID (`51025`), currency symbol (`FB`), and block explorer URL from the table, then save.\n3. Switch to FrostBit and confirm your `0x…` account and native balance in `FB`. If an older `51025` entry causes a ledger verification error, remove it or update its RPC URL to `https://frostbit.io/rpc` and reconnect.',
      },
      {
        heading: 'OKX Wallet browser extension',
        body: '1. Unlock OKX Wallet. Open the network selector at the top of the wallet and choose Add network.\n2. Enter the settings from the table. Use the full address ending in `/rpc` for the RPC URL and the homepage for the block explorer URL. Save the network.\n3. Select FrostBit from the network selector and check your active `0x…` account.',
      },
      {
        heading: 'Native transfers and verification',
        bullets: [
          'Once switched to FrostBit (`51025`), you can send FB directly to any `0x…` address using Send in MetaMask / OKX Wallet, or open My assets from the site wallet menu.',
          'Native FB transfers support at most **8 decimal places** (whole numbers or up to 8 decimals work; more than 8 decimals are rejected by the mainnet RPC).',
          'Before signing, verify the full `0x…` address, action, asset, quantity, and fees; for cross-chain deposits or account-chain withdrawals, use the page external-wallet selector and verify the exact network and address on ETH / BNB / Base / Arbitrum / TRON / BTC.',
        ],
      },
      {
        heading: 'Recover a failed connection',
        bullets: [
          'Wallet not detected: enable and unlock MetaMask or OKX Wallet, allow access to this site, and refresh; ensure another extension is not hijacking default provider injection.',
          'Ledger verification error on chain `51025`: an older RPC entry is still saved in the wallet. Update its RPC URL to `https://frostbit.io/rpc` (or delete the old `51025` network and reconnect from the site).',
          'Wrong account or unresponsive popup: switch to the target account inside the wallet and reconnect; resolve any pending confirmation popup before clicking again.',
          'Nonce conflict, rejected signature, or timeout: inspect the previous transaction status first, refresh wallet network activity, and retry only after confirming no submission or a failed execution.',
        ],
      },
    ],
  },
  {
    id: 'asset-address',
    title: 'Assets and Addresses',
    summary: 'Understand the difference between the native DEX account address and external-chain deposit or withdrawal addresses.',
    params: [
      { name: 'DEX address', value: 'A 0x address used for DEX accounts and transaction signatures' },
      { name: 'External-chain address', value: 'A native BTC or EVM address used for deposits, withdrawals, and vault change' },
      { name: 'Asset identity', value: 'Consensus binds the normalized chain and native contract; symbol, decimals, and icons are local UI metadata' },
    ],
    sections: [
      { heading: 'Address rules', bullets: ['DEX account addresses use 0x followed by 40 lowercase hexadecimal digits.', 'BTC and EVM addresses remain native external-chain addresses.', 'Never substitute a DEX address for an external-chain destination.'] },
      { heading: 'Balance display', body: 'Balances may include available, frozen, position margin, or cross-chain assets. Check the asset detail before assuming the full displayed amount is spendable.' },
    ],
  },
  {
    id: 'account-rent',
    title: 'Account Rent',
    summary: 'Eligible 0x accounts are rent-free when nominal FB or one genesis asset meets its threshold. Otherwise keep an active FB rent period; rent is measured by block height.',
    params: [
      { name: 'Rent-free threshold', value: '10 nominal FB, or one genesis asset meeting its own threshold; do not combine different assets' },
      { name: 'Genesis thresholds', value: 'BTC 0.00013; ETH on each supported chain 0.004; BNB 0.014; TRX 30; each genesis USDT / USDC / DAI asset 10' },
      { name: 'Measurement', value: 'Fixed quantities, not live USD values; count available, frozen, and supported owned collateral for the same asset. Each chain is separate.' },
      { name: 'Rent rate', value: '100 minimum FB units per block, about 0.000001 FB' },
      { name: 'Nominal FB', value: 'FB still owned across balance buckets, stake, margin, and supported claims' },
      { name: 'User focus', value: 'Rent status, spendable FB, pending rent, required funding, and recycle height' },
    ],
    sections: [
      { heading: 'What counts', bullets: ['Any one of the 15 genesis assets meeting its threshold stops new rent accrual. 6 USDT plus 6 USDC does not combine into a 12 USD exemption. Incoming FB first pays rent already owed.', 'An active FB rent period does not cancel orders or convert assets. When rent needs funding, unfilled spot and futures orders are cancelled to release frozen funds before limited attempts to buy FB through a direct market.', 'Conversion uses the previous block reference price with a 5% slippage bound and renews rent only with FB actually received. No bids, direct market, reference price, or acceptable price means the existing rent and cleanup rules continue.'] },
      {
        heading: 'Reading balances and funding rent',
        bullets: [
          'Open Account from Trading and find the rent panel labeled Account Rent Safety. Spendable FB deducts projected rent from recorded available FB at the displayed height. The balance is settled when account funds move or at the rent processing height.',
          'Pending rent is the accrued amount due. Unpaid rent is what remains after available FB is applied. Required funding may also include the balance needed to renew rent. Use spendable FB when checking amounts and fees.',
          'If the account needs funding, add the required FB before cleanup starts, then verify rent status and spendable balance. Meeting a rent-free threshold stops new rent accrual. Prior rent still has to be paid.',
        ],
      },
      { heading: 'Cleanup impact', body: 'If conversion still cannot fund rent, the account is cleared in batches and remaining assets, including unconverted assets, move to the protocol recycle account. Transfers cannot restore an account during cleanup. Cancelling futures orders does not release margin of an existing position. Positions and other business assets follow account cleanup rules. If the address has no live state, check its activity history for a rent cleanup entry (RENT_SWEEP) to confirm a prior rent cleanup.' },
    ],
  },
  {
    id: 'activation-fee',
    title: 'Account Activation Fee',
    summary: 'When a non-FB transfer leaves a 0x address with zero nominal FB below the exemption thresholds, the sender transfers an additional 0.01 FB to fund rent. The same rule applies to existing accounts.',
    params: [
      { name: 'Trigger', value: 'A non-FB transfer to a 0x address with zero nominal FB that remains below the rent exemption thresholds after receiving the asset' },
      { name: 'Activation fee', value: '0.01 FB' },
      { name: 'Nature', value: 'FB transferred to the recipient for rent activation, not a hidden trading fee' },
      { name: 'Important', value: 'The sender must have enough FB for both activation and transaction fees' },
    ],
    sections: [
      { heading: 'When it applies', body: 'The incoming amount counts toward the recipient’s total for that same genesis asset. If any rent exemption threshold is met after receipt, activation funding is unnecessary. Existing rent debt still follows the account rent rules.' },
      { heading: 'Before sending', body: 'Verify that the sender has enough FB for both transaction fees and activation.' },
    ],
  },
  {
    id: 'spot-trading',
    title: 'Spot Trading',
    summary: 'Spot orders exchange assets directly. Verify pair direction and quantity units, then reconcile orders, fills, and account balances.',
    params: [
      { name: 'Entry', value: 'Spot / Futures → Spot Trading' },
      { name: 'Trading fees', value: 'Taker 0.05% and maker 0% (+0.04% maker rebate)' },
      { name: 'Fee recipient', value: '4/5 (about 0.04%) goes to the counterparty maker; the remaining 1/5 (at least 1 min-unit, about 0.01%) goes to the block proposer’s reward address' },
      { name: 'Balances', value: 'Available funds can fund orders; resting orders hold frozen funds' },
    ],
    sections: [
      {
        heading: 'Check before submitting',
        images: [
          {
            src: '/docs-images/en/spot-order.png',
            alt: 'Spot order guide: STEP 1 open top Spot / Perp tab, STEP 2 select Spot and pair, STEP 3 choose Limit/Market and BUY/SELL, STEP 4 enter price and size, STEP 5 verify rebate and submit',
            caption: 'Five-step spot order flow: start from the top Spot / Perp tab, pick pair and side, enter price and size, and verify the +0.04% maker rebate.',
          },
        ],
        bullets: [
          'In BTC / ETH.USDT, quantity is BTC and the quoted payment asset is ETH.USDT. Assets from another chain, such as BNB.USDT, are separate balances.',
          'Select buy or sell, enter limit price and quantity, and review notional value, fees, available funds, and the FB runtime fee.',
          'A limit order can execute immediately against suitable orders, fill partially, or wait on the book. Use actual fills to determine execution price and quantity.',
          'In spot trading, makers pay 0% fee and each fill charges the taker 0.05% of the received asset (base for a buyer, quote for a seller), rounded down to the smallest unit: floor(takerFee * 4 / 5) is rebated directly to the counterparty maker, and the remainder goes to the block proposer’s reward address.',
        ],
      },
      {
        heading: 'Example: a 50 ETH.USDT buy order',
        bullets: [
          'In this example, buying 0.001 BTC at 50,000 ETH.USDT per BTC has a notional value of 50 ETH.USDT.',
          'A single taker fill of 0.0004 BTC at that price costs 20 ETH.USDT, leaving 30 ETH.USDT reserved. Once trading fees activate, the buyer pays 0.0000002 BTC from the proceeds and receives 0.0003998 BTC.',
          'Canceling the order removes only the remaining 0.0006 BTC from the book. After final confirmation, check that the remaining funds have been released.',
        ],
      },
      {
        heading: 'Verify after submission',
        images: [
          {
            src: '/docs-images/en/spot-verify.png',
            alt: 'Spot verification guide: STEP 1 open top Spot / Perp tab, STEP 2 check order book liquidity, STEP 3 inspect available and frozen balances, STEP 4 switch Open/Filled/All tabs, STEP 5 verify Order ID and TX',
            caption: 'After submitting, check frozen funds separately from lost balances and reconcile fills in My Orders.',
          },
        ],
        bullets: [
          'Use transaction details to check final success or failure, and order details for cumulative fills, remaining quantity, and order state.',
          'If available funds fall without a full fill, inspect frozen order funds. Do not place another order simply to refresh the display.',
          'Cancellation is another transaction. A fill that executes first can reduce what remains cancellable; reconcile final fills, the cancellation receipt, and account activity.',
        ],
      },
    ],
  },
  {
    id: 'futures-trading',
    title: 'Perpetual Futures',
    summary: 'Perpetual positions use margin to absorb profit and loss. Distinguish frozen order funds, position margin, funding, and realized PnL. Numbers below only explain the display.',
    params: [
      { name: 'Entry', value: 'Spot / Futures → Perpetual Futures' },
      { name: 'Leverage limit', value: 'The current form allows up to 100x; this is a limit, not a recommendation' },
      { name: 'Maintenance margin', value: '50 bps = 0.5% by default; check the current network' },
      { name: 'Core indicators', value: 'Quantity, margin, mark price, unrealized PnL, funding, and liquidation price' },
    ],
    sections: [
      {
        heading: 'Orders and reservations',
        images: [
          {
            src: '/docs-images/en/futures-order.png',
            alt: 'Perpetual order guide: STEP 1 open top Spot / Perp tab, STEP 2 select Perpetual and BTC / ETH.DAI, STEP 3 pick BUY/SELL, STEP 4 enter price, size, and leverage, STEP 5 submit after checking margin',
            caption: 'Five-step perpetual order flow: start from the top Spot / Perp tab, select Perpetual, set side, price, size, and leverage.',
          },
        ],
        bullets: [
          'Choose the pair and BUY / SELL direction, enter price, quantity, and leverage, and review available quote-asset margin and all fees.',
          'Unfilled opening orders reserve frozen funds; executed portions fund position margin. Cancelling a remaining order does not close the position created by its fills.',
          'Trading fees, FB runtime fees, funding, and margin are separate. Current-window funding displayed on screen is not necessarily an amount still awaiting deduction; use actual margin and position health to assess risk.',
        ],
      },
      {
        heading: 'Example: adding margin',
        bullets: [
          'Static arithmetic only: a 0.01 BTC position marked at 50,000 ETH.USDT per BTC has a notional value of 500 ETH.USDT. If margin is 100 ETH.USDT and you add 20, with no intervening fills, fees, or funding, margin becomes 120 while quantity remains 0.01 BTC.',
          'Click “Add Margin” on that position, enter the amount, and sign with the DEX wallet. After final success, reconcile the decrease in available balance with the increase in margin.',
          'Adding margin changes neither direction nor existing losses. Removing margin reduces the buffer. Liquidation price and health can continue to change with the market.',
        ],
      },
      {
        heading: 'Closing and partial execution',
        images: [
          {
            src: '/docs-images/en/futures-positions.png',
            alt: 'Perpetual positions and orders guide: STEP 1 open top Spot / Perp tab, STEP 2 switch to Perpetual, STEP 3 separate available margin and frozen orders, STEP 4 Open and Closed tabs, STEP 5 My Orders tab',
            caption: 'Track open positions, closed PnL, and unfilled opening orders separately.',
          },
        ],
        bullets: [
          'The current position-card “Close” action submits a market close for the entire remaining position. “Close All” submits requests for multiple positions in sequence; it does not guarantee simultaneous or equal-price execution.',
          'If a request to close 0.01 BTC only fills 0.004 BTC, inspect the remaining 0.006 BTC position and order. A submitted close request does not prove the position is zero.',
          'Before acting again, confirm the previous close transaction and current remaining quantity. The current page has no separate input for choosing a partial-close quantity.',
          'After a full close, inspect Closed Positions. Reconcile returned funds with realized PnL, trading fees, and funding rather than assuming the original margin is returned unchanged.',
        ],
      },
    ],
  },
  {
    id: 'funding-rate',
    title: 'Funding Rate',
    summary: 'Funding periodically transfers value between long and short positions to keep perpetual prices aligned with the reference market.',
    params: [
      { name: 'Funding interval', value: 'Currently 10 blocks by default; use the live network value' },
      { name: 'Funding-rate cap', value: '±75 bps = ±0.75% per settlement' },
      { name: 'Display basis', value: 'The current-window estimate is for display; settled funding is authoritative' },
      { name: 'User impact', value: 'Funding may increase or reduce position margin when settled' },
      { name: 'Miner focus', value: 'Watch periodic funding application, liquidation work, and block-time impact' },
    ],
    sections: [
      {
        heading: 'How it affects a position',
        images: [
          {
            src: '/docs-images/en/futures-funding.png',
            alt: 'Funding rate full-page guide: STEP 1 open top Spot / Perp tab, STEP 2 mark vs spot price, STEP 3 last settled rate and height, STEP 4 predicted next rate and height, STEP 5 insurance fund',
            caption: 'Perpetual funding metrics bar (full page): start from the top Spot / Perp tab; mark-to-spot divergence drives periodic funding (default 10 blocks).',
          },
        ],
        bullets: ['The sign of the rate determines which side pays.', 'Settlement is based on open position size and the applicable rate.', 'Pending funding affects effective margin only after the protocol-defined settlement logic.'] },
      { heading: 'Display versus settlement', body: 'The page may show an estimate for the current window. Use settled funding and position details for the authoritative amount.' },
    ],
  },
  {
    id: 'liquidation-risk',
    title: 'Liquidation Risk',
    summary: 'A position may be liquidated when its effective margin can no longer satisfy maintenance requirements.',
    params: [
      { name: 'Triggers', value: 'Mark-price movement, insufficient effective margin, funding, or liquidation execution' },
      { name: 'Maintenance margin', value: '50 bps = 0.5% by default' },
      { name: 'Maximum leverage', value: 'Up to 100x; higher leverage reduces the safety buffer' },
      { name: 'User action', value: 'Reduce exposure, add margin when supported, or close before the threshold' },
      { name: 'Miner action', value: 'Watch liquidation hooks, insurance-fund accounting, and conservation audits' },
    ],
    sections: [
      {
        heading: 'Warning signals',
        images: [
          {
            src: '/docs-images/en/futures-risk.png',
            alt: 'Liquidation risk guide: STEP 1 open top Spot / Perp tab, STEP 2 monitor mark price, STEP 3 watch insurance fund and ADL cap, STEP 4 manage leverage, STEP 5 review Closed positions for ADL profit',
            caption: 'Key liquidation and ADL indicators: track mark price, insurance fund, and leverage before reaching the threshold.',
          },
        ],
        bullets: ['Mark price approaches the liquidation price.', 'Margin ratio deteriorates or available margin becomes small.', 'Large pending funding or fast market movement increases risk.'] },
      { heading: 'Risk reduction', body: 'Reduce position size, add margin when supported, or close the position before the risk threshold is reached. Liquidation can execute across multiple price levels.' },
      {
        heading: 'Insurance-covered deleveraging and ADL',
        bullets: [
          'The protocol may reduce a profitable position when a counterparty liquidation leaves a shortfall. Activity records show insurance-covered deleveraging when the insurance fund pays the full profit due. They show ADL when some profit is withheld.',
          'The current cap is 80% of the gross price profit on each portion reduced by ADL. In the Closed section, compare gross price PnL, unpaid ADL profit, and net realized price PnL. Funding and trading fees are reported separately.',
        ],
      },
    ],
  },
  {
    id: 'fees-rebates',
    title: 'Fees and Referral Rebates',
    summary: 'Spot and futures charge by execution role and have different fee recipients. Futures referral discounts and rebates are calculated from the full fee.',
    params: [
      { name: 'Spot trading fees', value: 'Taker 0.05% (0.04% maker rebate + 0.01% block proposer) and maker 0%' },
      { name: 'Futures trading fees', value: 'Taker 0.05% and maker 0% (+0.03% maker rebate paid from taker fee; remainder to referral/insurance)' },
      { name: 'Futures referrer rebate', value: '20% of Full Fee' },
      { name: 'Futures referee discount', value: '10% of Full Fee' },
      { name: 'Other fee sources', value: 'Runtime fees, funding, activation, and protocol-specific actions' },
      { name: 'Where to verify', value: 'Transaction, fill, fee, referral, and account-activity records' },
      { name: 'Important', value: 'Actual execution and final receipts take precedence over estimates' },
    ],
    sections: [
      {
        heading: 'User verification',
        images: [
          {
            src: '/docs-images/en/fees-referral.png',
            alt: 'Referral and fee history guide: STEP 1 open top Account tab, STEP 2 copy invite link for 20% rebate, STEP 3 bind referrer for 10% discount, STEP 4 inspect fee and rebate tabs',
            caption: 'Open the top Account tab to manage invite links and verify actual fill fees and rebates.',
          },
          {
            src: '/docs-images/en/futures-fee-detail.png',
            alt: 'Perpetual fee breakdown: under Spot / Perp → Perpetual expand Fee Details to verify runtime fee, taker 0.05%, maker rebate +0.03%, and referral split',
            caption: 'Expand Fee Details inside Spot / Perp → Perpetual to verify runtime fees, maker rebates, and referral splits.',
          },
        ],
        body: 'The final fee is determined from actual fills, not only from the submitted order. Use transaction, trade, fee, and referral history to verify every charge, discount, and rebate.',
      },
    ],
  },
  {
    id: 'deposit-flow',
    title: 'Deposit Flow',
    summary: 'BTC uses a deposit address bound to the DEX recipient. Ethereum, BNB Chain, Base, Arbitrum, and TRON use recipient-bound contract deposits. External payment is followed by witnessing, a challenge window, and final DEX credit.',
    params: [
      { name: 'Entry', value: 'Bridge → Deposit' },
      { name: 'BTC evidence', value: 'txid plus the vout of the deposit output' },
      { name: 'Account-chain evidence', value: 'External transaction hash and deposit event binding recipient, asset, and amount' },
      { name: 'Completion', value: 'RECHARGE_FINALIZED with confirmed account credit' },
      { name: 'Challenge period', value: '300 blocks by default (use the request detail deadline height; block counts are not fixed wall-clock seconds)' },
      { name: 'Original witness evidence depth K', value: 'BTC: 2 blocks (automated witnesses require ≥ 3 confirmations); ETH / BNB / Base / Arbitrum: 64 blocks; TRON: 20 blocks' },
      { name: '51025 request cost', value: 'At least 0.01 FB prepaid witness fee, a separate 10 FB submitter bond, and the transaction runtime fee' },
    ],
    sections: [
      {
        heading: 'Check these details on every chain',
        bullets: [
          'Connect the DEX wallet, select asset and source network, and verify the DEX recipient field. Leaving it empty uses the current wallet 0x… address.',
          'Distinguish native coins from contract tokens. Source chain, contract address, and DEX asset ID identify a token; matching names do not combine balances.',
          'Keep external network fees in the external wallet. On 51025, a manual DEX credit request also needs an FB runtime fee, at least 0.01 FB prepaid witness fee, and another 10 FB of available balance for the submitter bond.',
          'On an enabled network, submitting a qualifying deposit for a different address also reserves 0.01 FB. The deposit page shows the minimum per asset. At final credit, the reserve pays the receiver if their spendable FB is below the minimum runtime fee. Otherwise it returns to the submitter, or to the rent recovery account if the submitter’s refund rights have been swept.',
        ],
      },
      {
        heading: 'BTC: obtain the current address before paying',
        images: [
          {
            src: '/docs-images/en/deposit-btc.png',
            alt: 'BTC deposit full-page guide: STEP 1 open top Bridge tab, STEP 2 select Deposit, STEP 3 pick BTC, STEP 4 verify DEX receiver address, STEP 5 fetch dedicated BTC deposit address before sending, STEP 6 optional FB gas top-up',
            caption: 'Full BTC deposit page: open Bridge → Deposit, pick BTC, and verify your 0x receiver before fetching the deposit address (wait if policy loading / FROST result unavailable appears).',
          },
        ],
        bullets: [
          'Select BTC, enter the DEX recipient, and click “Get Deposit Address”. Send to the complete BTC address returned for this request, not the displayed Vault public key or an old address.',
          'If the page confirms a registered watch, review its expiry and allow confirmation time so the transaction is mined before expiry. The operator verifies the UTXO, submits the DEX credit request, pays its fees, and locks its bond automatically. The submitter reward belongs to the operator, not the BTC payer.',
          'If automatic watching is unavailable, keep the txid, vout, and deposited amount, fill them in below, and click “Submit Deposit Request” to sign with the DEX wallet.',
          'For example, after paying exactly 0.010 BTC to the displayed address, save the txid and identify the vout containing that output. Change in another output is not the deposit.',
          'Do not pay again to trigger detection. Keep the original address, txid, vout, and watch-expiry information, then inspect the record or ask the operator to investigate.',
        ],
      },
      {
        heading: 'Account chains: use the contract deposit action',
        images: [
          {
            src: '/docs-images/en/deposit-account.png',
            alt: 'Account-chain deposit full-page guide: STEP 1 open top Bridge tab, STEP 2 select Deposit, STEP 3 pick asset or contract address, STEP 4 verify DEX receiver, STEP 5 connect wallet and deposit via contract, STEP 6 expand manual fallback',
            caption: 'Full account-chain deposit page: open Bridge → Deposit and never transfer directly to a Vault.',
          },
        ],
        bullets: [
          'For Ethereum, BNB Chain, Base, Arbitrum, or TRON, select source network and asset. For a token outside the catalog, choose Contract Address and enter the exact contract, then click “Prepare safe deposit”.',
          'Enter the quantity and select the external wallet. For contract tokens, connect and identify the token first; verify symbol, decimals, and raw amount. Restore metadata reads and review changes rather than guessing 8 or 18 decimals.',
          'Click the external-wallet deposit action. If token allowance is insufficient, the wallet first requests approval for this amount, then confirms the contract deposit. Native coins need no token approval. Check network, Vault, DEX recipient, amount, and fees at each prompt.',
          'Do not make an ordinary transfer to an account-chain Vault: it does not record the DEX recipient and cannot replace the contract deposit. Token approval alone also does not deposit funds.',
          'Save the external hash and wait for the deposit event. Use “Read deposit event” if needed. Once the page says the proof is ready, submit the deposit request below and approve the DEX transaction.',
        ],
      },
      {
        heading: 'Witnessing, challenge window, and credit',
        body: `Deposits do not settle on a wallet’s instant soft confirmation (\`latest\`). Each chain advances on its own external safety and finality frontier:

| Source chain | Auto-discovery frontier | Original witness PASS frontier & depth K | Typical wait expectation |
| --- | --- | --- | --- |
| BTC | Confirmed block | \`tip - 1\`, \`K = 2\` (≥ 3 confirmations) | Advances with Bitcoin mainnet blocks (typically 30+ minutes) |
| Ethereum (ETH) | \`finalized\` | \`finalized\`, \`K = 64\` | Waits for Ethereum finality and 64-block depth (typically ~13–18 minutes) |
| BNB Chain (BNB) | Confirmed block | \`finalized\`, \`K = 64\` | Waits for BSC finality and 64-block depth |
| Base | \`op-node safe\` (L1-posted batch) | \`op-node safe\`, \`K = 64\` | Sub-second soft confirmations do not count; waits for L1 batch posting (\`safe\`, typically a few minutes) |
| Arbitrum (ARB) | \`safe\` (L1-posted batch) | \`finalized\`, \`K = 64\` | Sub-second soft confirmations do not count; discovery waits for L1 batch posting (minutes), witness PASS waits for \`finalized\` (~13–18 minutes) |
| TRON (TRX) | \`solidified\` | \`solidified\`, \`K = 20\` | Waits for TRON solidified blocks and 20-block depth (~1 minute) |`,
        bullets: [
          'On-chain stages run in order: request submission → forward-beacon selection (6-block delay mixing 3 future block hashes) → original witness voting plus a 1-block grace period → 300-block default public challenge period → automatic credit (RECHARGE_FINALIZED). If original witnesses reach FAIL, the request is rejected directly after the grace period without entering public review. Earlier stages do not mean the balance is available.',
          'Before manually submitting a deposit request, wait for the chain’s required witness depth: BTC typically needs ≥ 3 confirmations (so automated witnesses selecting tip - 1 meet depth K = 2); on Arbitrum and Base, sub-second soft confirmations shown in wallets are not yet posted in an L1 batch or finalized—ETH / BNB / Arbitrum require finalized, Base requires op-node safe, and TRON requires solidified. Submitting before the required depth is reached can leave automated witnesses abstaining and cause the voting round to time out and reselect. See [Witness Tasks and Voting](#docs_center/witness-mining-workflow) for full evidence rules.',
          'After the challenge window with no active valid dispute, the request reaches RECHARGE_FINALIZED. If challenged, inspect arbitration and use the final decision to determine credit or rejection.',
          'On 51025, final PASS returns the submitter’s 10 FB bond. It allocates two floor(gross / 10,000) shares in the deposited asset: one to the submitter and one shared by eligible PASS witnesses. The receiver gets gross minus both shares. Final FAIL forfeits the bond and pays no successful-deposit reward. The prepaid witness fee settles separately from gross.',
          'Use Bridge → History and Recharge Witnessing to check request ID, gross external amount, state, and deadline height, then verify the net credit in Account Center.',
        ],
      },
      {
        heading: 'External success without DEX credit',
        bullets: [
          'Check external execution and confirmations, then the BTC address/vout or account-chain event recipient, contract, and amount. Successful approval is not a successful deposit.',
          'For an account-chain deposit, check DEX credit status first. If the previous DEX request is confirmed failed or rejected and the page allows retry, reuse the original deposit proof. This resubmits the claim on the original payment and does not require another external transfer.',
          'If the DEX request is pending, its result is unknown, configuration changed, or an old local record cannot be restored, retain the original evidence and hash before further action.',
          'Saving the record and starting another deposit starts a separate payment; it does not cancel or complete the first. A credited deposit proof cannot be used for a second credit.',
        ],
      },
    ],
  },
  {
    id: 'withdraw-flow',
    title: 'Withdrawal Flow',
    summary: 'Request with your DEX wallet and wait for SIGNED, then complete the account-chain claim or BTC broadcast. A successful DEX request deducts funds; external delivery requires a separate check.',
    params: [
      { name: 'Entry', value: 'Bridge → Withdraw; resume an existing withdrawal from History' },
      { name: 'Keep', value: 'DEX request transaction ID, withdrawal ID, and external hash' },
      { name: 'Account-chain fees', value: 'The claim wallet pays external execution fees; the recipient is fixed' },
      { name: 'BTC fees', value: 'Deducted from the requested amount; the broadcaster does not pay that miner fee again' },
      { name: 'Account-chain execution order', value: 'The vault executes batches in sequence for their key epochs. The external contract must finish pending old batches before switching keys' },
    ],
    sections: [
      {
        heading: 'Check before requesting',
        bullets: [
          'Expand the asset selector to use My Assets or search by name or address. Verify source network and contract; matching names do not make assets interchangeable across chains.',
          'For contract tokens, identify decimals through the corresponding external wallet when prompted. Check available quantity, decimal places, fees, and FB runtime balance; never guess decimals after a read error.',
          'Enter the external recipient on the target network. A successful request fixes this address; the claim step cannot change it. Verify the full address before signing in the DEX wallet.',
          'For account chains, prepare the external currency or resources needed to claim. The signatures bind the original request, vault, key epoch, and batch sequence. Open that request when claiming.',
        ],
      },
      {
        heading: 'Step 1: DEX request and signing',
        images: [
          {
            src: '/docs-images/en/withdraw-step1.png',
            alt: 'Full-page withdrawal guide: STEP 1 open top Bridge tab, STEP 2 switch to Withdraw, STEP 3 pick asset, STEP 4 check balance, STEP 5 enter fixed destination, STEP 6 enter amount and reward, STEP 7 submit request, STEP 8 claim after SIGNED, STEP 9 resume by ID',
            caption: 'Complete withdrawal page (click to zoom): open Bridge → Withdraw for Step 1 request, Step 2 external claim, and Resume a withdrawal.',
          },
          {
            src: '/docs-images/en/withdraw-monitor.png',
            alt: 'Withdrawal monitor full-page guide: STEP 1 open top Withdrawals tab, STEP 2 filter by chain or refresh, STEP 3 QUEUED batching, STEP 4 SIGNING jobs, STEP 5 DEX signed requests requiring external claim or broadcast',
            caption: 'Open the top Withdrawals tab to track queue and signing progress. DEX signed does not prove external delivery.',
          },
        ],
        bullets: [
          'Wait for final execution of the DEX request. Success deducts the requested amount and creates the withdrawal record. Keep both its DEX transaction ID and withdrawal ID.',
          'QUEUED means waiting. If the request needs an active Vault, balance, or BTC UTXOs, inspect the withdrawal monitor for the reason and progress.',
          'After Claim reserves funds, signing begins. SIGNED unlocks step two and means the signature is available, not that the external transaction has been broadcast or delivered.',
          'Return through Bridge → History → Continue Withdrawal, or use Resume a Withdrawal and select the matching ID type before entering a DEX request transaction ID or withdrawal ID.',
        ],
      },
      {
        heading: 'Step 2: claim on an account chain',
        bullets: [
          'For Ethereum, BNB Chain, Base, Arbitrum, or TRON, check the fixed recipient, asset, amount, Vault, and signing epoch, then connect a supported wallet for that network.',
          'The payer can differ from the recipient but must have sufficient execution fees on the correct network. EVM transactions use the network native currency; TRON needs resources or TRX, with a suitable feeLimit.',
          'Click “Pay fees and claim in wallet”, review network and fees, and approve. A package carrying a Vault handover can cost more to execute; use the current wallet estimate.',
          'A committee handover can finalize on DEX before it executes externally. The external account-chain vault applies the handover only after pending signed batches from the old epoch execute in sequence. If claiming reports a pending old batch or a sequence mismatch, keep the original withdrawal ID and error and follow that request.',
          'After a hash is returned, wait for the external-execution check to confirm the Vault executed, and inspect the external explorer. A locally saved hash or wallet submission message alone is not delivery.',
          'After an external failure, check its hash, execution status, and signature validity. Correct network or fee issues and retry the claim on the original withdrawal. Do not create another DEX withdrawal to retry claiming.',
        ],
      },
      {
        heading: 'Step 2: obtain or broadcast the BTC transaction',
        bullets: [
          'Networks with the BTC broadcast service enabled attempt automatic broadcast. You can also use the supported OKX Wallet action or download the transaction and dependencies for a BTC broadcast tool.',
          'Broadcast parent dependencies in the package order before the withdrawal transaction; parents already present need not be broadcast again. Use the complete raw transaction, not internal signature debugging fields.',
          'For a requested debit of 0.005 BTC, the recipient gets that amount minus the assigned miner fee shown in the result. The broadcaster need not fund that same miner fee from another wallet.',
          'A txid or tool acceptance is not confirmation. Verify transaction contents and confirmations on BTC. Continue using the same txid after broadcast instead of creating a second DEX withdrawal.',
        ],
      },
      {
        heading: 'When cancellation is possible',
        bullets: [
          'Only the original requester can cancel while the request is QUEUED and before FROST Claim starts. The page or History shows Cancel Withdrawal when applicable.',
          'Cancellation is a new DEX transaction with a runtime fee. If Claim executes first, cancellation fails and does not stop signing.',
          'The requested amount returns to available DEX balance only after successful cancellation reaches CANCELLED. Prior runtime fees are not refunded by this action. SIGNING or SIGNED requests cannot be cancelled to recover the amount.',
        ],
      },
      {
        heading: 'Use the original record during recovery',
        bullets: [
          'If the DEX request definitively failed without deducting the withdrawal amount, fix the issue and request again. If a rejected prompt or timeout leaves submission uncertain, check the transaction first.',
          'Keep using the same withdrawal ID once a valid record exists. For stalled queueing or signing, give the operator the IDs, current stage, and error instead of creating another debit.',
          'If the claim has executed, stop there. If the RPC is unavailable, keep checking. When you see a key-rotation warning, check the original withdrawal and execution status on the external vault before taking further action.',
        ],
      },
    ],
  },
  {
    id: 'vault-signing',
    title: 'Vaults and Distributed Signing',
    summary: 'A vault is an address or contract that holds cross-chain assets. Withdrawals and authority handovers require both a threshold signature from the operator committee and an independent signature from the fixed Guardian.',
    params: [
      { name: 'Vault definition', value: 'A protocol address or contract that holds real external assets backing cross-chain DEX balances' },
      { name: 'Control model', value: 'The operator committee reaches its signing threshold and the fixed Guardian authorizes the same request independently' },
      { name: 'Committee source', value: 'Regular reviews select the Top K Active miners meeting maturity and stake-lock requirements' },
      { name: 'Term review', value: '120,960 finalized blocks, about seven days at five seconds per block' },
      { name: 'User-visible', value: 'Vault, epoch, signing stage, request status, and external payload' },
      { name: 'Miner-visible', value: 'DKG sessions, signing jobs, participant state, vault balance, and errors' },
      { name: 'Committee / Threshold', value: 'K = 4 / 8 / 20 / 32 / 64 / 100; t = 3K/4 = 3 / 6 / 15 / 24 / 48 / 75' },
    ],
    sections: [
      {
        heading: 'What is a vault?',
        images: [
          {
            src: '/docs-images/en/vault-overview.png',
            alt: 'Vault DKG full-page overview: STEP 1 open top Vault DKG tab, STEP 2 pick a chain vault, STEP 3 review vault funds and inflows, STEP 4 view DKG lifecycle diagram',
            caption: 'Open the top Vault DKG tab to inspect active vaults across all six chains, real balances, and DKG stages.',
          },
        ],
        bullets: [
          'BTC vaults use a Taproot script to verify the operator and Guardian signatures. The vault contracts on Ethereum, BNB Chain, Base, Arbitrum, and TRON verify each signature separately.',
          'Real assets from deposits enter a vault. The DEX records the corresponding cross-chain balance only after deposit finalization, and later pays withdrawals from an eligible vault.',
          'A vault is neither a user wallet nor an account that a node operator may spend freely. Committee members may sign only confirmed protocol requests.',
          'A vault is identified by its network, Vault ID, and Key Epoch. Available balances are tracked per asset, and normal service uses an ACTIVE vault.',
        ],
      },
      {
        heading: 'Operator committee and Guardian responsibilities',
        images: [
          {
            src: '/docs-images/en/vault-keys.png',
            alt: 'Vault dual-signature full-page guide: STEP 1 open top Vault DKG tab, STEP 2 select BTC Vault #0, STEP 3 operator committee threshold public key, STEP 4 fixed Guardian public key, STEP 5 View details links to original requests',
            caption: 'Full vault details page (click to zoom): both the operator committee threshold key and fixed Guardian key must authorize withdrawals and handovers.',
          },
        ],
        body: 'Operator committee members each hold one key share and combine enough shares to produce the operator signature. The fixed Guardian independently verifies and signs the same request with a separate key. Withdrawals and handovers require both authorizations. See Protocol → Vault DKG for both public keys.',
      },
      {
        heading: 'How the committee is formed',
        bullets: [
          'A candidate must be Active and must have remained Active for the vault-maturity period. Probation miners are probed for availability only: they do not vote and cannot enter the vault candidate pool.',
          'Candidates are ranked by mature stake in descending order. Ties go first to the miner that became Active earlier, then to the lower miner index. The first K are selected. Every stake top-up completes its own maturity period before it affects this ranking.',
          'Only K = 4 / 8 / 20 / 32 / 64 / 100 are valid committee sizes. Their fixed thresholds are t = 3K/4: 3 / 6 / 15 / 24 / 48 / 75. The threshold does not fall when fewer participants are available.',
          'Selection alone does not activate the committee. Members must complete DKG commitments, share exchange, dispute handling, and group-public-key validation. If the fixed K / t cannot be completed, that DKG attempt fails and retries with replacements; it does not shrink the committee or lower the threshold.',
          'After validation, the membership, group public key, and Key Epoch are written into vault state. The vault performs normal signing only after it becomes ACTIVE.',
        ],
      },
      {
        heading: 'DKG and FROST signing',
        bullets: [
          'DKG lets the committee jointly create a group public key and individual key shares without ever creating or storing one complete private key.',
          'A withdrawal template is first validated and reserved by an on-chain Claim. Every participant independently rebuilds and checks the network, asset, amount, recipient, vault, epoch, and template hash.',
          'FROST combines enough valid shares into the operator signature. SIGNED means the DEX verified and recorded both authorizations. Check external broadcast, execution, and confirmation separately.',
          'A committee rotation creates a new Key Epoch. An old vault may become DRAINING or DEPRECATED and hands service to the new vault after asset migration.',
        ],
      },
      {
        heading: 'How fixed terms are reviewed',
        bullets: [
          'In production, a larger tier activates only when the number of eligible mature candidates reaches 100 × K: 800 for K=8, 2,000 for K=20, 3,200 for K=32, 6,400 for K=64, and 10,000 for K=100. The genesis vault starts at K=4.',
          'The first review is due 120,960 blocks after the committee actually activates. Changes in headcount, ranking, or availability are evaluated at term end. Elapsed time depends on block production.',
          'If the member set is unchanged at review, the term renews with the same key and Key Epoch even if the ranking changed. If too few eligible candidates remain, the current committee and threshold stay in place and review continues at later heights. An active K tier never shrinks automatically.',
          'When enough eligible candidates form a different committee at term end, the new members run DKG. The old operator group and the fixed Guardian then authorize the handover. The old committee retains its signing capability until the relevant handover is complete.',
        ],
      },
      {
        heading: 'Normal waiting and abnormal signals',
        bullets: [
          'A short wait is normal because enough participants must be online. External congestion, maintenance, and vault rotation can extend processing time.',
          'For one delayed withdrawal, determine whether it is queued, waiting for vault balance, waiting for committee signatures, or already has an external transaction.',
          'If many withdrawals remain in signing for a long time, operators should inspect committee availability, threshold progress, vault balance, external-chain health, and migration state.',
          'Do not bypass template verification, lower the threshold, or resubmit a withdrawal merely because it is waiting; those actions increase custody and duplicate-debit risk.',
        ],
      },
    ],
  },
  {
    id: 'cross-chain-status',
    title: 'Track Cross-chain Progress',
    summary: 'Check the DEX transaction result, cross-chain processing stage, and external execution separately. Interpret “success” in the context of the stage showing it.',
    params: [
      { name: 'Deposits', value: 'Bridge → History; Recharge Witnessing → request progress' },
      { name: 'Withdrawals', value: 'Bridge → History / Resume a Withdrawal; withdrawal monitor' },
      { name: 'External result', value: 'Read account-chain Vault execution, or inspect BTC txid and confirmations' },
    ],
    sections: [
      {
        heading: 'Read the stage before acting',
        images: [
          {
            src: '/docs-images/en/bridge-history.png',
            alt: 'Bridge history full-page guide: STEP 1 open top Bridge tab, STEP 2 switch to History, STEP 3 refresh status, STEP 4 inspect ID, height, and SUCCEED state, STEP 5 paginate records',
            caption: 'Open Bridge → History to check your wallet’s deposit and withdrawal records.',
          },
          {
            src: '/docs-images/en/recharge-track.png',
            alt: 'Recharge witness tracking full-page guide: STEP 1 open top Witness tab, STEP 2 filter by chain and status, STEP 3 expand a row, STEP 4 review the 4-stage evidence trail, STEP 5 copy external tx hash',
            caption: 'Open the top Witness tab and expand any request to follow submission, voting, challenge window, and finalization.',
          },
        ],
        body: '| Display | Meaning | Next step |\n| --- | --- | --- |\n| External deposit complete / event found | Payment or evidence is available; DEX credit is not yet guaranteed | Confirm a witness request exists and inspect it |\n| Selection / voting / challenge window | Deposit verification continues | Check deadline height and disputes |\n| RECHARGE_FINALIZED | Final DEX credit | Reconcile account and asset activity |\n| QUEUED / SIGNING | DEX withdrawal queue or signing | Check Vault, planning, or signing progress |\n| SIGNED | A signed withdrawal result exists | Claim on the account chain; check BTC broadcast and confirmations |\n| External unchecked / RPC unavailable | Execution evidence is unavailable | Connect the correct wallet and retain the original hash |\n| External unclaimed / pending | Completion has not been observed | Check whether another device submitted it before retrying |\n| Vault confirms successful execution | The contract confirms execution of this request | Inspect the external record and fixed recipient |\n| CANCELLED | DEX cancellation succeeded | Check the refund; do not claim |',
      },
      {
        heading: 'Recover the original record',
        bullets: [
          'For deposits, keep network, external hash, recipient, asset, and amount. Also keep BTC vout or the account-chain deposit event and DEX request ID.',
          'For withdrawals, keep both the DEX request transaction ID and withdrawal ID. Select the matching ID type when resuming; an external TxHash is not a DEX request ID.',
          'Local history may be incomplete after changing device, browser, or node. Query the original ID. Wallet feedback without chain evidence does not establish delivery.',
        ],
      },
      {
        heading: 'Find original requests and BTC outputs by Vault',
        images: [
          {
            src: '/docs-images/en/btc-utxos.png',
            alt: 'BTC vault UTXO full-page guide: STEP 1 open top Vault DKG tab, STEP 2 select BTC vault #0, STEP 3 review DEX registered unspent UTXOs, STEP 4 expand Outpoint for txid:vout',
            caption: 'Open Vault DKG → BTC Vault #0 and expand Outpoint to inspect the exact txid:vout.',
          },
        ],
        bullets: [
          'In Protocol → Vault DKG, select the network and Vault, then expand Vault Requests. Choose View details under Witness Requests or Withdraw Requests to open the original DEX request in a new tab with the selected miner node.',
          'For a BTC Vault, DEX registered UTXOs shows custody addresses, amounts, sources, and reservation status. Expand Outpoint for txid:vout. Copy an address or open it in mempool.space where the network supports a link.',
          'The table shows registered outputs that the DEX has not marked spent. Check the external chain for current BTC confirmations. For a new deposit, get an address for the DEX recipient from Bridge → Deposit.',
        ],
      },
      {
        heading: 'What to provide for investigation',
        body: 'Provide network, DEX account, asset ID or contract, amount, time, request ID, external hash, current stage, and full error. For deposits, state whether you used automatic watching, manual reporting, or an account-chain contract deposit. Never send private keys, seed phrases, or wallet passwords.',
      },
    ],
  },
  {
    id: 'explorer-backend',
    title: 'Install and Run the Explorer Backend',
    summary: 'Run your own Explorer on Linux, connect it to FrostBit mainnet, and compare its indexing progress with the official Explorer.',
    sections: [
      {
        heading: 'Use the release bundle',
        body: 'Download `dex-<version>-linux-amd64.zip` from [FrostBit Releases](https://github.com/commonstate-labs/frostbit/releases/latest), extract it, and enter `dex/`. The backend executable is `explorer` and the website is in `explorer_web/dist/`. Set `CONFIG_DIR` to the mainnet configuration directory. Check that `genesis.json` specifies chain ID `51025`, then set `NODE` to the host and port of a reachable, trusted node listed in the mainnet `peers.json`.',
      },
      {
        heading: 'Connect to a mainnet node',
        body: 'Set `DEX_EXPLORER_NODE_CA_FILE` to the path of the trusted node certificate in PEM format. If the certificate name differs from the connection address, export `DEX_EXPLORER_NODE_SERVER_NAME` with the name on the certificate. Configure query credentials if the node requires them. The command uses the default HTTP listener behind an HTTPS reverse proxy on the same host and writes the Explorer index to `--data-dir`.',
        codeLabel: 'Bash',
        code: `DEX_EXPLORER_NODE_CA_FILE="\${DEX_EXPLORER_NODE_CA_FILE:?}" \\
./explorer \\
  --config-dir="\${CONFIG_DIR:?}" --peers="$CONFIG_DIR/peers.json" \\
  --sync-node="\${NODE:?}" \\
  --web-dir=./explorer_web/dist --data-dir=./explorer_data \\
  --ip-tls=false --admin-listen=""`,
      },
      {
        heading: 'Check the service and index',
        body: 'In another terminal, set `EXPLORER_ORIGIN` to the full HTTPS address of your new Explorer. Check its node list and `sync_height`, then compare that height with the [sync status on frostbit.io](https://frostbit.io/api/sync/status). A new index takes time to catch up to mainnet.',
        codeLabel: 'Bash',
        code: `curl -fsS "\${EXPLORER_ORIGIN:?}/api/nodes"
curl -fsS "$EXPLORER_ORIGIN/api/sync/status"`,
      },
      {
        heading: 'Maintain the spot asset list',
        body: 'The default list uses the active network’s genesis.json. To add a verified asset, pass the file path with --spot-asset-list and restart Explorer. Use the network’s chain_id and the full asset_id. The interface displays label and source. The optional decimals field formats group depth. verification_url can link to the issuer’s HTTPS confirmation. Set include_genesis to false to use only the groups in the file.',
        codeLabel: 'JSON',
        code: `{
  "chain_id": 51025,
  "include_genesis": true,
  "assets": [{
    "asset_id": "<FULL_ASSET_ID>",
    "label": "Example asset",
    "source": "Example issuer",
    "decimals": 6
  }]
}`,
      },
      {
        heading: 'Build from source',
        body: 'Download `frostbit-<version>-source.zip` from the same release and enter its source root. Use Go 1.27.5 and Node.js 22.12 or a later 22.x version. After building, run the same start command with `./frostbit-explorer` as the executable and `./explorer/dist` as `--web-dir`.',
        codeLabel: 'Bash',
        code: `npm --prefix explorer ci
npm --prefix explorer run build
go build -mod=readonly -trimpath -o ./frostbit-explorer ./cmd/explorer`,
      },
    ],
  },
  {
    id: 'agent-api',
    title: 'API & AI Agent Integration',
    summary: 'Machine-readable discovery files (llms.txt, SKILL.md, OpenAPI 3.1), public Explorer query APIs, 0x EIP-712 actions, escrowed Session Keys, and the native post-quantum pq-wallet CLI.',
    params: [
      { name: 'Chain ID', value: '51025 (FrostBit Mainnet)' },
      { name: 'Discovery index', value: 'https://frostbit.io/llms.txt · /llms-full.txt · /openapi.json · /.well-known/skills/index.json' },
      { name: 'Trading skill', value: 'https://frostbit.io/skills/frostbit-agent-trading/SKILL.md' },
      { name: 'Node ops skill', value: 'https://frostbit.io/skills/frostbit-node-ops/SKILL.md' },
      { name: 'Reference signer', value: 'explorer/scripts/agent-sign.mjs (reuses ethers and the repository EIP-712 action schema)' },
    ],
    sections: [
      {
        heading: 'Crawler & Skill Discovery',
        body: 'FrostBit publishes static, JavaScript-free agent entrypoints directly under the site origin so crawlers and coding agents can load accurate instructions without guessing:',
        bullets: [
          '`/llms.txt`: concise index of FrostBit architecture, skills, OpenAPI schema, and docs.',
          '`/llms-full.txt`: full English documentation and all `SKILL.md` contents in one plain-text bundle.',
          '`/.well-known/skills/index.json`: structured list of `SKILL.md` files (`frostbit-agent-trading` and `frostbit-node-ops`).',
          '`/openapi.json`: OpenAPI 3.1.0 specification for public Explorer, market, oracle, governance, bridge, wallet, and Session Key APIs.',
        ],
      },
      {
        heading: 'API Methods, Pair Format, and Error Handling',
        body: 'Before wiring an automated client or AI agent, account for three strict conventions on `https://frostbit.io/api`:',
        bullets: [
          'POST-only query endpoints (`GET` returns `405`): `/api/address`, `/api/recentblocks`, `/api/recenttxs`, `/api/wallet/nonce`, `/api/wallet/receipt`, `/api/wallet/deposit-address`, `/api/wallet/action/prepare`, `/api/wallet/action/submit`, `/api/wallet/submittx`, and `/api/session/submittx`.',
          'HTTP 200 error envelope: `/api/wallet/submittx`, `/api/session/submittx`, `/api/wallet/nonce`, `/api/wallet/receipt`, `/api/wallet/deposit-address`, `/api/address`, `/api/recentblocks`, and `/api/recenttxs` return HTTP `200` with `{"error":"..."}` on failure. Always verify `!resp.error` (and `resp.ok === true` on submit routes).',
          'Canonical 32-byte AssetID pairs: pass the exact `pair` string returned by `/api/tradingpairs` or `/api/oracle/markets` into `/api/orderbook`, `/api/trades`, `/api/klines`, and `/api/future/*`. Aliases like `FB_ETH.DAI` can silently return an empty book.',
          'Required query parameters: `/api/tokens` requires exactly one of `type=all`, `type=bridged`, or `addresses=<CSV>`; `/api/market/orientation` requires all three of `node`, `asset_a`, and `asset_b`; `/api/btc/deposit_status` requires lowercase 64-hex `tx_hash`.',
        ],
      },
      {
        heading: 'Three Execution Paths: Session Key, 0x EIP-712, and pq-wallet',
        body: 'Never share a main account private key with an autonomous bot. Pick the least-privilege execution path for your account type:',
        bullets: [
          'Escrowed Session Keys (`session:<32-hex>`, recommended for trading bots): protocol-enforced 5-kind allowlist (`order` ADD/REMOVE, `future_order`, `future_order_cancel`, `future_add_margin`, `future_remove_margin`), explicit escrow funding, and `CLOSING` wind-down on revoke/expiry. Relay via `POST /api/session/submittx` (returns `ok`, `tx_id`, `preview_ticket`).',
          '0x EIP-712 Actions: non-browser agents may call `POST /api/wallet/action/prepare` and `POST /api/wallet/action/submit` without an `Origin` header (`Host: frostbit.io` is still enforced). Covers 24 actions including spot/perp orders and cancels, `frost_withdraw`, `frost_withdraw_cancel`, `recharge_request`, `set_referrer`, token admin, witness ops, and `session_*`.',
          'Post-Quantum CLI (`pq-wallet`, `ML-DSA-65` / `pq1...`): supports trading, cancellations, margin, withdrawals, `frost-withdraw-cancel`, `recharge-request`, `miner-add-stake`, `gov-*`, and `session-*`. Because `frostbit.io` does not proxy native node `/tx` or `/getaccountbalances` (`404`), use `--offline --format base64` and relay through `POST /api/wallet/submittx` (returns `ok` and `tx_id`).',
          'Nonce tracking: `POST /api/wallet/nonce` returns finalized `nonce`, plus atomic `pending_nonce` for `0x` accounts when wallet deployment is configured. For `pq1...` and `session:<32-hex>`, `pending_nonce` is omitted; increment locally when pipelining and reconcile via receipt on nonce conflicts.',
        ],
      },
      {
        heading: 'Cross-Chain Deposits, Withdrawals, and Safety Limits',
        bullets: [
          'Call `POST /api/wallet/deposit-address` (rate-limited to 1 request per 15s per client, burst 5). For BTC, wait for `watch_registered: true` before sending funds, then poll `GET /api/btc/deposit_status?tx_hash=<64_HEX_LOWER>`. For account chains, call `depositNative` or `approve` + `depositToken` on the returned Vault entry.',
          'Before requesting a withdrawal, check `GET /api/frost/withdraw/availability`. Queued, unclaimed withdrawals can be cancelled with `frost_withdraw_cancel` (`0x` EIP-712 or `pq-wallet frost-withdraw-cancel`).',
          'Once a withdrawal reaches `SIGNED`, read `raw_tx_hex` (not internal debug `raw_tx`) from `GET /api/frost/withdraw/detail` or `/api/frost/withdraw/result` to broadcast on BTC or claim on EVM/TRON.',
        ],
      },
      {
        heading: 'Quick Start with agent-sign.mjs',
        codeLabel: 'Bash',
        code: `cd explorer
# Query wallet deployment & canonical pairs
curl -sS https://frostbit.io/api/wallet/network
curl -sS https://frostbit.io/api/tradingpairs

# Cancel a spot order using a 0x EIP-712 key (key read from env, never argv)
AGENT_SIGN_KEY="0x<YOUR_KEY>" node scripts/agent-sign.mjs eip712 \\
  --base https://frostbit.io \\
  --account 0x<YOUR_0X_ADDR> \\
  --action order \\
  --fields '{"op":"REMOVE","baseToken":"","quoteToken":"","side":"BUY","amount":"0","price":"0","opTargetId":"<ORDER_ID>","isMarket":"false","maxSlippageBps":"0"}'`,
      },
    ],
  },
  {
    id: 'search-records',
    title: 'Search Transactions, Blocks, and Accounts',
    summary: 'Use global search and detail pages to inspect authoritative transaction, block, and account information.',
    params: [
      { name: 'Transaction search', value: 'Use transaction ID to inspect execution status, receipt, fee, error, and block height' },
      { name: 'Account search', value: 'Use 0x address to inspect balances, nonce, orders, positions, stake, and activity' },
      { name: 'Block search', value: 'Use height or block ID to inspect ordered transactions, proposer, and finality' },
    ],
    sections: [
      { heading: 'Search guidance', bullets: ['Distinguish pending submission, failed execution, and finalized success.', 'Use transaction ID, account, pair, status, and block height together when narrowing an issue.', 'A transaction hash alone does not prove successful execution; the final receipt is authoritative.'] },
      {
        heading: 'Switch Explorer backends',
        bullets: [
          'On [frostbit.io](https://frostbit.io), the default Current Explorer (same-origin) uses the official site’s backend.',
          'To cross-check a record with another mainnet backend, open the globe menu in the upper right, enter a trusted or self-hosted mainnet backend URL (for example, `https://explorer.example.com`), and select + to add it and switch.',
          'Switching reloads queries and live subscriptions. Check the selected miner node, finalized height, and original transaction or request ID. Select Current Explorer (same-origin) to return to the default.',
        ],
      },
    ],
  },
  {
    id: 'node-health',
    title: 'Node Health',
    summary: 'Node health combines connectivity, finalized height, synchronization state, block activity, and protocol worker status.',
    params: [
      { name: 'Healthy state', value: 'Height advances, nodes agree, and latency remains stable' },
      { name: 'Minimum mining stake', value: '32 FB by default' },
      { name: 'Minimum witness stake', value: '32 FB by default' },
      { name: 'Exit lock', value: '50 blocks by default for witnesses and 100 blocks for node miners. Case duties or vault handover can extend the wait.' },
      { name: 'Risk state', value: 'Stalled height, state divergence, latency spikes, or cross-chain backlog' },
      { name: 'Priority', value: 'Determine whether the problem is local or network-wide before changing state' },
    ],
    sections: [
      { heading: 'Routine observation', bullets: ['Finalized height advances near the network frontier.', 'Peers remain connected and consensus is not paused for catch-up.', 'No persistent errors appear in cross-chain, storage, or finalization workers.', 'Compare the local node with several trusted peers; one remote height is only a lag hint.'] },
    ],
  },
  {
    id: 'activity-history',
    title: 'Activity and History',
    summary: 'Review account actions, completed orders, trades, positions, fees, transfers, and archived protocol records.',
    params: [
      { name: 'User purpose', value: 'Verify transfers, orders, fills, positions, fees, rewards, deposits, and withdrawals' },
      { name: 'Support purpose', value: 'Reconstruct an issue from account, transaction ID, status, and height' },
      { name: 'Miner purpose', value: 'Correlate user-visible outcomes with node logs and protocol state' },
    ],
    sections: [
      { heading: 'Troubleshooting basis', body: 'Open orders and positions remain active state; completed records move to query or archive history. Use transaction ID, account, pair, status, and height together, and remember historical data may be pruned under configured disk pressure.' },
    ],
  },
  {
    id: 'witness-mining-overview',
    title: 'Witness Mining Overview',
    summary: 'Witness miners independently verify cross-chain deposit facts and submit on-chain votes. They do not produce blocks, and witness participation does not grant control of a vault.',
    params: [
      { name: 'Core duty', value: 'Verify external-chain transactions, vote on time, and participate in challenges and arbitration' },
      { name: 'Minimum stake and case capacity', value: '32 FB minimum registration stake by default; at least 10 FB of unreserved stake is required per case to accept new assignments (the live Witness Mining page takes precedence)' },
      { name: 'Voting and runtime-fee boundary', value: 'Original witness PASS votes can be submitted by automation connected to synchronized external nodes, or signed through the web wallet after verifying the canonical external chain and filling all four block-evidence fields; original-witness FAIL rejections and arbitration votes do not require evidence. Successful protocol votes refund the runtime fee; failed or non-compliant votes do not' },
      { name: 'Requirements', value: 'Reliable availability, independent external-chain verification, and protected signing keys' },
      { name: 'Reward source', value: 'Prepaid witness fees and 51025 successful-deposit asset rewards for valid witness participation' },
      { name: 'Main risk', value: 'Wrong votes may forfeit case collateral (10 FB), and unfinished duties delay withdrawal. Silence or being offline is not itself fined' },
    ],
    sections: [
      { heading: 'Different from node mining', bullets: ['Witness miners verify cross-chain deposits; node miners validate transactions, participate in consensus, and produce blocks.', 'The roles have separate stake and status; both require independent registration confirmed by a finalized receipt, and node-miner status does not imply witness eligibility.', 'One operator may perform both roles. Check duties, staked balances, monitoring, and recovery separately; simply running a node does not replace external verification.'] },
      {
        heading: 'Automation, case capacity, and runtime fees',
        bullets: [
          'Original witness PASS votes must commit external-chain block evidence: they can be submitted by automation connected to synchronized external nodes, or manually signed through the web wallet after verifying the canonical external chain and filling all four block-evidence fields (automation remains recommended for routine operation). Submitting wrong or orphaned block evidence risks losing the 10 FB case collateral if arbitration rules FAIL.',
          'Each new case requires at least 10 FB of unreserved available stake for per-case collateral. Even with 32 FB registered, an account whose stake is fully reserved by open cases will not be selected for new cases.',
          'Successfully executed original witness votes and arbitration votes refund their FB runtime fee. Failed, non-compliant, non-member, or expired votes do not refund the runtime fee.',
        ],
      },
      { heading: 'Who should participate', body: 'This role fits operators who can remain available, understand external-chain confirmation rules, independently verify evidence, and accept responsibility for each vote.' },
      { heading: 'Hardware and external data', body: 'When running a DEX node too, follow Recommended Hardware and Capacity. Witness work also requires available, synchronized external RPCs. Self-hosted Bitcoin, EVM, and TRON nodes require additional CPU, RAM, SSD capacity, and synchronization space; the DEX 1.5 TB requirement does not cover all those chains.' },
    ],
  },
  {
    id: 'witness-mining-join-exit',
    title: 'Join, Stake, and Exit',
    summary: 'Register and stake through Witness Miner. To exit, submit a request, finish existing case duties, then claim the remaining stake in a separate transaction.',
    params: [
      { name: 'Entry point', value: 'Protocol → Witness Miner' },
      { name: 'Minimum total stake', value: 'Currently 32 FB by default' },
      { name: 'Exit', value: 'Request exit, wait for the lock and case duties to end, then select Claim Stake' },
      { name: 'Unstake lock', value: '50 blocks by default, counted from the exit request’s execution height. Use the unlock height shown on the page.' },
      { name: 'Return destination', value: 'Available FB balance of the original witness staking address' },
    ],
    sections: [
      { heading: 'Register and stake', bullets: ['Use a long-lived 0x account and reserve enough FB for transaction fees.', 'Verify that external-chain data sources, networking, time, and alerting can operate continuously.', 'In Protocol → Witness Miner, enter the stake amount and select **Register & Stake**. Keep enough available FB after staking.', 'Check the finalized registration receipt, witness status, and staked amount. Registration makes the account eligible for selection when it meets the protocol requirements.'] },
      {
        heading: '1. Request exit',
        bullets: [
          'Open Protocol → Witness Miner and connect the original 0x staking wallet on the same network. Keep enough available FB to pay for both the exit request and the claim.',
          'In the active witness card, select **Request exit** and confirm the wallet signature. Save the TxID and check the transaction details for finalized success.',
          'Once the request succeeds, the status changes to `UNSTAKING` and new case assignments stop. Record the execution height as the starting point for the lock.',
        ],
      },
      {
        heading: '2. Wait for the lock and close existing cases',
        bullets: [
          'Compare **Current Height**, **Unlock Height**, and the blocks left. For example, a request executed at height 1,000 with the default 50-block lock reaches its earliest claim height at 1,050. Follow the block height when the time estimate differs.',
          'Keep fulfilling assigned deposit witness, ordinary arbitration, and final-court duties. Check that both **Open cases** and **Reserved for cases** show zero. If a field shows `--`, refresh the state on a synchronized node before assuming the duty has cleared.',
          'A case can remain open after you vote or after it disappears from Pending Requests. A final-court seat can also keep a case open with zero reserved stake. Follow the case through final settlement.',
        ],
      },
      {
        heading: '3. Claim the remaining stake',
        bullets: [
          'When the lock has elapsed and both case counters are zero, select **Claim Stake** with the same wallet. Confirm the second transaction and check its own TxID for finalized success.',
          'Check that witness-locked FB drops to zero and the remaining stake appears in the original address’s available FB balance. The on-chain witness state becomes `EXITED` and the panel returns to the registration form.',
          'Case rewards credit automatically when the case settles. Claim Stake returns only the principal left after penalties. If penalties reduce the stake to zero, the claim fails with `nothing to claim`.',
        ],
      },
      {
        heading: 'When an action is unavailable',
        bullets: [
          'If the claim is disabled, check the unlock height and both case counters. Repeating the exit request cannot advance either condition.',
          'If a transaction is pending or failed, look up its TxID before retrying. Check the receipt, selected network, connected staking address, and available FB for fees.',
        ],
      },
    ],
  },
  {
    id: 'witness-mining-workflow',
    title: 'Witness Tasks and Voting',
    summary: 'A witness task moves through forward-beacon selection, atomic case-collateral reservation, independent external verification with block-evidence voting, grace and challenge periods, and possible arbitration.',
    params: [
      { name: 'Selection and voting cadence', value: '6-block forward-beacon delay mixing 3 future block hashes; defaults to 20 selected witnesses (minimum 4 to start) reserving 10 FB each; 10-block voting period, 60% threshold, 1-block grace period, 300-block public challenge period; 20-block reselection cooldown' },
      { name: 'Original PASS evidence', value: 'Requires recharge-block and reference-block heights and canonical hashes; VM runs O(1) validation referenceHeight - rechargeHeight + 1 >= K; FAIL, ABSTAIN, and arbitration votes do not require evidence fields' },
      { name: 'External min depth K', value: 'BTC: 2 blocks (automated witnesses use tip - 1, requiring ≥ 3 confirmations); ETH / BNB / Base / Arbitrum: 64 blocks; TRON: 20 blocks' },
      { name: 'Voting entry boundary', value: 'Automation connected to synchronized external nodes is recommended; the web wallet also supports original-witness PASS with four manually entered block-evidence fields, as well as original-witness FAIL rejections and arbitration votes' },
    ],
    sections: [
      {
        heading: 'Selection, voting, grace, and challenge cadence',
        bullets: [
          'After submission, a deposit request waits for forward-beacon selection with a 6-block delay mixing 3 future block hashes to prevent grinding. Selection defaults to 20 witnesses (minimum 4 to start) and enters original voting only after the entire group atomically reserves 10 FB per witness for the case.',
          'The default voting period is 10 blocks with a 60% consensus threshold. Once the threshold is reached, a 1-block grace period lets remaining selected witnesses submit their votes. PASS then enters the default 300-block public challenge period, while FAIL rejects the request directly after the grace period.',
          'A split original-witness round (both PASS and FAIL votes without reaching consensus threshold) automatically triggers protocol arbitration with no public funding.',
          'If eligible candidates or unreserved stake are insufficient, or if a voting round times out, reselection retries after a 20-block cooldown; requests that cannot recover over the long term are conservatively rejected.',
        ],
      },
      {
        heading: 'Original witness PASS block evidence and per-chain depth',
        body: `| Chain | Min depth K | Auto-witness reference block | Challenge / arbitration frontier | Notes |
| --- | --- | --- | --- | --- |
| BTC | 2 | tip - 1 | tip | Guards against 1-block tip orphans; requires at least 3 confirmations before voting PASS |
| ETH / BNB / Arbitrum | 64 | finalized | finalized | Both reference block and verification frontier use finalized |
| Base | 64 | op-node safe | op-node safe | Both reference block and verification frontier use op-node safe |
| TRON | 20 | solidified | solidified | Both reference block and verification frontier use solidified |`,
        bullets: [
          'Every original-witness PASS vote must commit four external block-evidence fields: recharge block height, canonical recharge block hash, reference block height, and canonical reference block hash. BTC and TRON hashes must be 64 lowercase hex characters; EVM chains (ETH / BNB / Base / Arbitrum) require 0x plus 64 lowercase hex characters.',
          'During execution, the VM performs only O(1) deterministic format and depth checks: referenceHeight - rechargeHeight + 1 >= K, without querying external chains. Non-compliant PASS votes fail immediately without modifying state and do not refund the runtime fee.',
          'FAIL, ABSTAIN, and arbitration-stage votes do not require these four external evidence fields.',
        ],
      },
      {
        heading: 'Automation and web-wallet boundary',
        bullets: [
          'In the original-witness stage, the web wallet provides four block-evidence inputs with live per-chain depth and canonical lowercase hex validation, EIP-712 clear signing, and Explorer pre-submission checks. For manual BTC votes, still choose tip - 1 as the reference block (at least 3 confirmations) to guard against 1-block orphans; automation connected to synchronized external nodes remains recommended for routine operations.',
          'During arbitration, participants may still submit PASS or FAIL through either the web wallet or automation after independently verifying the external chain.',
          'Automated witnesses abstain from voting whenever confirmation depth is below K under the chain’s reference-block rule or external nodes are not ready—they never fabricate reference blocks or copy other witnesses. Always confirm vote execution from the finalized receipt.',
        ],
      },
      {
        heading: 'Evidence verification in challenges and arbitration',
        bullets: [
          'Challenge monitors and arbitrators inspect each original PASS vote’s committed fields: verify that both the recharge block and reference block lie on the local canonical chain, the reference block has reached the chain’s verification frontier, and the deposit transaction sits in the committed recharge block matching the requested asset, amount, and recipient (for BTC, also excluding internal protocol vault change and migration outputs).',
          'If the deposit itself is false, or fewer than ceil(consensusThreshold% × selectedWitnessCount) original PASS votes have valid verified evidence, vote FAIL. A single forged evidence vote does not penalize an honest majority that still meets the threshold.',
          'Automatic no-funding arbitration triggered by a split original-witness round judges strictly by the external deposit facts rather than the original PASS evidence-vote threshold.',
          'If external RPC state is uncertain or a committed reference block has not yet reached the local verification frontier, conservatively abstain or wait for synchronization rather than guessing.',
        ],
      },
    ],
  },
  {
    id: 'witness-mining-rewards-risk',
    title: 'Rewards, Challenges, and Slashing',
    summary: 'Understand prepaid witness rewards, per-case collateral, three expanding ordinary arbitration rounds, and a fixed four-member final court. Timeouts cause another voting round, not a default verdict.',
    params: [
      { name: 'Witness fee', value: 'Collected into escrow before work; eligible rewards are paid automatically at final settlement' },
      { name: 'Case collateral', value: '10 FB per original witness per case; at least 10 FB per ordinary arbitrator per case' },
      { name: 'Public challenge period', value: '300 blocks by default; public challenge contributions are accepted only during this window (use the request deadline height)' },
      { name: 'Challenge threshold', value: 'max(10 FB, 10% of this case’s original-witness collateral snapshot)' },
      { name: 'Ordinary arbitration', value: 'Three expanding rounds (4 / 8 / 16 members and 75% threshold by default; live network config takes precedence)' },
      { name: 'Round deadline', value: '10,000 blocks for each ordinary or final-court round' },
      { name: 'Final court', value: 'Four fixed members; three matching votes in the same round are required' },
      { name: 'Vote meaning', value: 'PASS means the deposit evidence is valid; FAIL means it is invalid' },
    ],
    sections: [
      { heading: 'Rewards' },
      { heading: 'Prepaid fees and automatic payment', level: 3, bullets: [
        'The requester actually pays the witness fee before work starts. It remains in escrow until final settlement; a declared fee amount cannot create rewards without payment.',
        'Eligible original witnesses, ordinary arbitrators, and final-court members whose effective votes match the final result share the witness fee equally. Each address receives one fee share across roles and rounds.',
        'A wrong frozen original or ordinary position disqualifies the address from all case rewards, even if a later role voted correctly. An address serving only on the final court earns a fee share only through a matching vote in the deciding court round.',
        'Rewards are transferred automatically to balances after final settlement. There is no separate Claim Reward step. A fee with no eligible recipient is burned.',
        'When a deposit finishes without arbitration, settlement distributes its prepaid witness fee and releases this case’s duties and reservations; it does not slash witnesses.',
      ] },
      { heading: 'Challenges' },
      {
        heading: 'Funding and admission',
        level: 3,
        images: [
          {
            src: '/docs-images/en/recharge-arbitration.png',
            alt: 'Deposit challenge and arbitration full-page guide: STEP 1 open top Witness tab, STEP 2 witness roster overview, STEP 3 expand arbitration rules, STEP 4 compare rejected and completed vote counts',
            caption: 'Open the top Witness tab and expand Arbitration Rules to review the three ordinary rounds, four-member final court, and vote outcomes.',
          },
        ],
        bullets: [
        'Contribute only while the deposit remains in its public challenge period and the case is still fundraising. An admitted case cannot accept more contributions, and a finalized deposit cannot be challenged again.',
        'Find the request in its public challenge window under Deposit Witness, connect the DEX wallet, and review the contribution amount. The challenge button refreshes the quote and submits a contribution with a built-in reason; it has no custom reason or evidence-attachment field. Check the debit before signing and retain verifiable external evidence separately.',
        'The threshold is max(10 FB, 10% of this case’s original witness reserves), using the frozen original-stage snapshot rather than later registration stake changes. Follow the original request to verify the contribution transaction and challenge state.',
        'The first contribution creates CHALLENGE_FUNDING. Each new contribution must be at least 10 FB and is actually deducted from available FB into the same case; multiple addresses may contribute.',
        'Once total contributions reach the threshold, the deposit becomes RECHARGE_CHALLENGED and the challenge becomes CHALLENGE_PENDING_SELECTION, waiting for its future-block selection beacon.',
        'If the public period ends before funding reaches the threshold, every contributor automatically receives the exact principal back. Ordinary arbitration and final-court retries do not collect that principal again.',
        'Apart from public-funded challenges during the challenge period, a split original-witness round (both PASS and FAIL votes without reaching threshold) triggers automatic protocol arbitration with no public funding and no fabricated contributor principal.',
        'Include reproducible evidence: the external transaction, block height, output index where applicable, asset, destination, amount, and confirmations. Confirm the finalized receipt and case state after submission.',
      ] },
      { heading: 'Challenge states', level: 3,
        body: `| State | Meaning | What to check |
| --- | --- | --- |
| RECHARGE_CHALLENGE_PERIOD | The original result is public and funding may still be open | Publicity deadline and contribution quote |
| CHALLENGE_FUNDING | Contributions have not yet activated arbitration | Actual total, required amount, and automatic refund after an underfunded deadline |
| CHALLENGE_PENDING_SELECTION | The admitted case is waiting for selection or a scheduled selection retry | Selection height and qualified candidates; this is not a verdict |
| CHALLENGE_ACTIVE | An ordinary or final-court voting round is open | Stage, fixed round identity, members, required votes, and deadline |
| CHALLENGE_FINALIZED | The challenge has finished, including an underfunded closure | Deposit status, final votes where present, principal refunds, rewards, and burns |`,
      },
      { heading: 'Ordinary arbitration: three rounds', level: 3, bullets: [
        'Ordinary arbitration has three rounds with increasing planned committee sizes. Each round lasts 10,000 blocks and may finish early when the required number of votes agrees.',
        'Ordinary arbitration defaults to 4, 8, and 16 planned members with a 75% threshold (live network config takes precedence).',
        'The voting threshold uses the planned committee size. Fewer selected or online participants do not reduce it. Votes from different rounds never combine to reach a threshold.',
        'At the start of the third ordinary round, freeze the four highest-staked eligible ACTIVE registered witnesses as this case’s final court. Rank by total registration stake, with address order breaking ties. If fewer than four qualify, wait for a scheduled selection retry.',
        'If the third ordinary round expires without a result, freeze the ordinary-stage positions and enter the final court.',
      ] },
      { heading: 'Fixed final court and repeated voting', level: 3, bullets: [
        'The case retains the same four court members after selection. Later stake rankings, exit requests, or offline periods do not replace them.',
        'Three members must vote the same direction in the same round to decide. With fewer than three matching votes, the 10,000-block deadline clears current-round ballots and starts another round with the same members.',
        'There is no retry limit, replacement of inactive judges, terminal “unable to decide” result, lowered threshold, or automatic win or loss caused by timeout. A case can wait indefinitely for its fixed court.',
        'Final-court members post no additional case bond for that role. Existing original-witness or ordinary-arbitrator obligations still apply when the same address served those roles.',
        'Being offline, abstaining, or casting a minority final-court vote does not itself cause a penalty. Only the deciding court round supplies court fee votes.',
      ] },
      { heading: 'PASS, FAIL, and challenge success', level: 3, bullets: [
        'PASS means the external deposit evidence is valid; FAIL means it is invalid. These directions do not mean “uphold” and “overturn” the original result.',
        'The challenge succeeds when the final evidence direction differs from the original result. Final PASS permits deposit finalization; final FAIL rejects the deposit.',
        'ABSTAIN counts toward neither direction. It consumes that address’s ballot for the current round but does not erase its last valid ordinary-stage direction.',
        'Sign the current case and ballot-round identity. Old-round, duplicate, late, and non-member ballots cannot contribute to the decision.',
      ] },
      { heading: 'Collateral and responsibility' },
      { heading: 'One protected reservation per case and address', level: 3, bullets: [
        'Each original witness reserves 10 FB for the case. Each ordinary arbitrator guarantees at least 10 FB. If an address has multiple bonded roles, reserve the largest required amount and only top up the difference.',
        'Repeated rounds do not create duplicate collateral. Reservations across cases cannot exceed real locked stake, and one case cannot consume collateral reserved for another.',
        'Original-stage positions are frozen independently. During ordinary arbitration, a later valid directional vote may correct an earlier ordinary vote; the last valid direction freezes when that stage ends.',
        'A frozen original or ordinary position opposite to the final result forfeits the address’s case collateral once and excludes it from all case rewards. Later correct court voting cannot erase that responsibility.',
        'If arbitration reaches a final FAIL—whether because the deposit is invalid or because original PASS evidence is insufficient or forged—the deposit is not credited and every address with a frozen original-witness PASS position forfeits its case collateral (10 FB) and loses all case reward eligibility.',
        'Silence and continued offline periods are not fined. Remaining case collateral is released from its reservation at closure; registration stake still follows the safe-exit requirements.',
      ] },
      { heading: 'Distribution when the challenge succeeds', level: 3, bullets: [
        'Refund each contributor’s actual principal first. Principal refunds are separate from reward eligibility, including for a contributor who is a court member or has a wrong frozen position.',
        'Of the collateral actually slashed, burn 10%. Allocate 45% to eligible challenge contributors in proportion to their contributions, and 45% equally among eligible correct original witnesses and ordinary arbitrators.',
        'If either reward group has no eligible recipient, burn that group’s allocation. Do not give it to the other group.',
        'A qualifying non-court address that both contributed and voted correctly may receive payments from both groups. Each address is counted once within each group.',
        'Every final-court address is excluded from both slash-reward groups, even if it also contributed or served an earlier role. Court members may still receive eligible prepaid witness-fee shares.',
      ] },
      { heading: 'Distribution when the challenge fails', level: 3, bullets: [
        'Pool the failed challenge’s actual principal with any collateral actually slashed in that case. Divide the entire pool equally among eligible correct original witnesses and ordinary arbitrators on the winning side.',
        'Final-court addresses cannot receive any part of this pool, even through another role. If no eligible non-court recipient exists, burn the pool.',
        'The failed challenge principal is not refunded. Prepaid witness fees are settled separately under the fee-eligibility rules.',
      ] },
      { heading: 'Exact amounts and monitoring', level: 3, bullets: [
        'All amounts use integer minimum units. Proportional and equal allocations use deterministic remainder handling, so recipients may differ by one minimum unit and every collected unit is accounted for.',
        'Payments and burns never exceed funds actually collected or slashed. Case reservations are not an extra source of money.',
        'For a waiting case, check the current stage, round identity, deadline, member list, and finalized vote receipts. Waiting or repeated voting is not a reason to submit another challenge.',
        'After closure, verify principal refunds, fee payments, each reward pool, actual collateral debits, burns, and released duties against finalized records and account balances.',
      ] },
    ],
  },
  {
    id: 'witness-mining-operations',
    title: 'Daily Operations and Troubleshooting',
    summary: 'Witness operations should prevent missed selections, stale external-chain data, unverified votes, and loss of evidence during a challenge.',
    params: [
      { name: 'Monitor', value: 'Registration, pending tasks, vote receipts, external-chain sync, and challenge alerts' },
      { name: 'Alert on', value: 'Approaching deadlines, failed votes, stalled external heights, or abnormal selection behavior' },
      { name: 'Preserve', value: 'Request ID, external transaction, verification height/source, vote txID, and timestamps' },
    ],
    sections: [
      { heading: 'Checklist', bullets: ['Registration and stake remain valid, with enough available FB for fees.', 'External-chain nodes are synchronized and independent sources agree on confirmations.', 'Pending, voted, and challenged tasks continue to update; check automatic rewards, refunds, and withdrawable exit stake separately.', 'Vote transactions finalize without nonce, signature, balance, or timeout errors.'] },
      { heading: 'Failure order', body: 'Pause automated voting and keep the task and its external evidence. Check node connectivity, the external data source, the wallet signature, and the transaction receipt. Resume submissions once read-only checks agree. Skip expired tasks.' },
      { heading: 'Symptoms and next steps', body: `| Symptom | Check first | Next step |
| --- | --- | --- |
| No new tasks | Registration, stake, reserved case collateral, and new requests on the network | No assignments alone do not prove downtime; verify candidate eligibility |
| RPC timeouts or frozen external height | Network, source height, connectivity, and rate limits | Repair or switch to a verified source; do not guess votes |
| Failed vote | Final receipt, current round, deadline, balance, and nonce | Check inclusion before retrying a still-valid, unexecuted task |
| Original witness PASS fails and charges runtime fee | Whether all four evidence fields are present, block hashes use canonical lowercase hex, depth meets >= K, and the committed blocks match the request’s source chain | Provide 64-char lowercase hex for BTC/TRON or 0x + 64-char lowercase hex for EVM with depth >= K (BTC 2 / EVM 64 / TRON 20) on the matching canonical chain; synced automation remains recommended for routine submissions |
| BTC has 2 confirmations but automated witness has not voted PASS | Current BTC confirmations, the tip - 1 reference-block rule, and local confirmations config | Normal protection: automated witnesses select tip - 1 as the reference block to guard against 1-block tip orphans, so at least 3 confirmations are needed to reach K = 2; if local confirmations is set higher, wait until that local threshold is met |
| Exit stake cannot be claimed | Lock period and all old case duties | Finish existing duties and claim when eligible |` },
    ],
  },
  {
    id: 'node-mining-overview',
    title: 'Node Mining Overview',
    summary: 'Node miners run full nodes, validate transactions, vote in consensus, and produce blocks when eligible, helping maintain network finality through correct and timely participation.',
    params: [
      { name: 'Core duty', value: 'Stay synchronized, validate blocks, participate in consensus, and produce blocks when eligible' },
      { name: 'Minimum stake', value: 'Currently 32 FB by default' },
      { name: 'Addressing', value: 'DEX accounts use 0x; advertise_addr must be reachable by peers' },
      { name: 'Main risk', value: 'Downtime reduces earnings; equivocation or key compromise can cause removal or slashing' },
    ],
    sections: [
      { heading: 'Participation requirements', bullets: ['Prepare a dedicated host meeting the Hardware and Capacity guide: minimum entry is 4 vCPU, 8 GB RAM, and 200 GB SSD (SSD is mandatory — do not use HDD); for high load and long-term operation, 10 cores, 64 GB RAM, and ≥ 1.5 TB NVMe SSD are recommended.', 'The node hot address owns and locks miner stake. Choose a long-lived fixed reward address; both rewards and remaining exit principal go there.', 'Use the correct node keys, chain ID, environment, and advertised address.', 'Finish synchronization and validate node health before joining mining.'] },
      { heading: 'Not the same as a witness', body: 'Node mining maintains DEX consensus and block production; witness mining verifies external deposits. A node can register separately as a witness, but the duties and risks remain distinct.' },
    ],
  },
  {
    id: 'node-mining-hardware',
    title: 'Recommended Hardware and Capacity',
    summary: 'Minimum entry for one DEX miner node is 4 vCPU, 8 GB RAM, and 200 GB SSD (SSD is mandatory — do not use HDD). For high load and long-term operation, use a dedicated Linux host with 10 physical cores / 20 threads, 64 GB RAM, ≥ 1.5 TB NVMe SSD, and ≥ 100 Mbps public bandwidth.',
    params: [
      { name: 'Minimum entry', value: '4 vCPU, 8 GB RAM, 200 GB SSD (SSD is mandatory — do not use HDD)' },
      { name: 'Recommended CPU', value: '10 physical cores / 20 threads; Intel Xeon Gold 5115 @ 2.40 GHz or equivalent or better performance' },
      { name: 'Recommended memory', value: '64 GB RAM' },
      { name: 'Required storage', value: 'SSD is mandatory (no HDD); minimum 200 GB SSD, recommended ≥ 1.5 TB NVMe SSD for long-term high-load operation' },
      { name: 'Recommended OS', value: 'Ubuntu 24.04 LTS, x86_64' },
      { name: 'Networking', value: 'Public bandwidth ≥ 100 Mbps (about 12.5 MB/s), stable public endpoint; mainnet default port 19000/TCP and 19000/UDP, subject to network configuration' },
    ],
    sections: [
      { heading: 'What this baseline covers', body: '4 vCPU / 8 GB RAM / 200 GB SSD is the minimum entry baseline (SSD remains strictly required because HDD cannot sustain StateDB random I/O). 10 physical cores / 64 GB RAM / 1.5 TB SSD is the recommended baseline for sustained high load and long-term retention. Neither is a promise of TPS, sync time, or returns. Consider CPU model, physical cores, and memory together; shared vCPU counts do not guarantee equivalent sustained performance. Allocate additional resources for Explorer indexing, load generators, or external-chain nodes.' },
      { heading: 'Capacity and headroom', bullets: [
        '1.5 TB means allocated node data capacity, not 1.5 TB permanently free. Account separately for the OS and other services.',
        'Databases, checkpoints, query history, temporary sync files, and logs all require space. Initial database size is not a capacity forecast.',
        'Keep at least 20% free and alert before reaching that point as an operational recommendation. Use observed daily growth and remaining days to plan expansion.',
        'Verify the SSD mount and filesystem. Docker named volumes follow the Docker data directory; adding an SSD does not move an existing volume.',
        'Self-hosted Bitcoin, EVM, or TRON nodes require separate SSD, memory, and sync headroom. The 1.5 TB baseline does not include their databases.',
      ] },
      { heading: 'Network and isolation', bullets: [
        'Register the public host and port of the node. From another host, verify that the advertised port accepts inbound TCP and UDP traffic.',
        'Public bandwidth must be at least 100 Mbps (about 12.5 MB/s). Check the provider’s public allowance, shared limits, and traffic caps, maintain stable bidirectional connectivity, and monitor throughput, packet loss, and peer latency. A negotiated NIC rate such as 10 GbE does not establish guaranteed public bandwidth.',
        'Restrict management access to operator sources; do not expose SSH, secret services, or debug endpoints without access controls.',
        'Run one identity per process. For FROST, run at most one participant on a host and distribute participants across independent control domains.',
      ] },
      { heading: 'Read-only host checks', body: 'ROTA=0 reports non-rotating media. For cloud disks, also verify the provider’s SSD type and sustained I/O specifications. Use df to inspect the actual data filesystem and mount.', codeLabel: 'Bash', code: `lscpu
free -h
lsblk -d -o NAME,MODEL,SIZE,ROTA
df -hT
sudo docker info --format '{{.DockerRootDir}}'` },
    ],
  },
  {
    id: 'node-mining-deploy-join',
    title: 'Quick Node Deployment',
    summary: 'Run the Docker image from the FrostBit mainnet release on Linux / Ubuntu. Prepare the mainnet configuration and keys, start synchronization, then register the node.',
    params: [
      { name: 'Prepare', value: 'Ubuntu host, frostbit-node from the release, the published image digest and five configuration files, and separately stored key files' },
      { name: 'Open ports', value: '19000/TCP and 19000/UDP' },
      { name: 'Minimum total stake', value: 'Currently 32 FB by default' },
      { name: 'Automated', value: 'Pinned-image pull, strict configuration checks, address derivation, unique public-IP selection, secret installation, node startup, and duplicate-safe registration' },
    ],
    sections: [
      {
        heading: 'Prepare once',
        body: 'From the FrostBit mainnet release, obtain frostbit-node, the image reference including its sha256 digest, and the matching config.json, genesis.json, frost_default.json, witness_default.json, and peers.json. Put the five public files in one directory and keep the node secp256k1 private key outside the release directory. When FROST is enabled, retain the original independent 32-byte wrap key: the tool never derives, generates, or overwrites it. Use an independent long-lived 0x reward address.',
        codeLabel: 'Bash',
        code: `sudo apt-get update
sudo apt-get install -y docker.io
sudo systemctl enable --now docker
cd /path/to/extracted/frostbit-release`,
        bullets: [
          'The private-key file must contain exactly one 64-character hexadecimal token, must not be a symlink, and must not be group/world-writable. Never put the key in argv, environment variables, the repository, or an image.',
          'Fund the derived hot address with at least 32 FB plus fees. 3200000000 raw units equals 32 FB.',
          'Set `FROSTBIT_NODE_IMAGE` to the complete image reference from the mainnet release, including `@sha256:` and its digest. Start only once you have the image reference and matching mainnet configuration.',
          'Verify that the configuration specifies mainnet chain ID 51025 and uses the trust root published with that release.',
        ],
      },
      {
        heading: '1. Pull the image and start synchronization with one command',
        body: 'frostbit-node pulls the release image by digest, validates all five public files, chain ID, and trust manifest inside that image, and passes the private key through a read-only file descriptor to derive the miner address. A single usable public IPv4 is selected automatically; NAT, multiple public addresses, or ambiguous detection require an explicit inbound-mapped endpoint. No source checkout, Git installation, or Go toolchain is required.',
        codeLabel: 'Bash',
        code: `sudo ./frostbit-node up \\
  --image "\${FROSTBIT_NODE_IMAGE:?}" \\
  --network-dir /secure-import/network-release/config/runtime \\
  --private-key-file /secure-import/miner/private_key \\
  --frost-wrap-key-file /secure-import/miner/frost_wrap_key \\
  --reward-address REPLACE_WITH_FIXED_0X_REWARD_ADDRESS`,
        bullets: [
          'Omit --frost-wrap-key-file when FROST is disabled. Existing FROST data must keep its original wrap key; a database backup cannot decrypt signing shares without it.',
          'For NAT, multiple public IPs, or failed automatic selection, append --advertise-endpoint YOUR_PUBLIC_IPV4:19000. The script never calls a third-party “what is my IP” service.',
          'Image ID, configuration digest, identity, and endpoint are bound to the container and data volume. A mismatched rerun fails instead of silently replacing them or creating another identity.',
        ],
      },
      {
        heading: '2. Register after synchronization',
        body: 'Inspect the logs first. After synchronization, same-height block-ID agreement, and public TCP/UDP reachability are verified, run registration. --confirm-ready acknowledges those external checks; registration is the only phase that signs and submits the 32 FB stake transaction.',
        codeLabel: 'Bash',
        code: `sudo docker logs -f --tail 100 frostbit-node

# After acceptance, run this in another terminal:
sudo ./frostbit-node register --confirm-ready`,
        bullets: [
          'The container is running and the node is not syncing; finalized height advances and its block ID matches several trusted nodes at the same height.',
          'From another host, verify inbound TCP and UDP reachability for the advertised endpoint and check that peer, signature, state-root, and storage errors are not persistent.',
          'The hot address can fund 32 FB plus fees, and you verified the reward address, mainnet configuration, and chain ID 51025. Commands read the node-generated configuration without Explorer.',
          'A dynamic one- or two-block lag is display state, not a permanent registration lock. What matters is that synchronization is inactive and the common-height block ID matches.',
          'Registration first queries current miner state. An exact identity, reward, and endpoint match is a no-op; any mismatch stops before MinerTx ADD can become an unintended top-up.',
          'Submitted only means submitted. Save tx_id and use local status to check miner registration and locked stake; query the receipt with miner-register status --tx-id=<tx_id>. The webpage can provide an independent view.',
          'After a timeout or disconnect, normal register refuses to create a new nonce. Only for an unresolved result, append --resubmit-unresolved; it sends the identical raw transaction from the state file.',
          'Successful first registration starts in Probation. Stay synchronized and publicly reachable until protocol conditions promote it to Active; immediate block production is not guaranteed.',
          'An already registered node does not register again on restart. Repeating the same command is a no-op only when the on-chain identity matches exactly.',
        ],
      },
      {
        heading: 'Operations and security boundary',
        body: 'The tool installs configuration and keys at fixed read-only mount locations and uses a volume bound to the miner address, chain ID, image, and configuration digest. Use a trusted secret-fetch workflow when keys must not persist on the VPS. Never delete the state directory to bypass unresolved-transaction protection. For the native Linux binary, see [Miner Key Encryption and Manual Unlock](#docs_center/node-mining-keystore).',
        codeLabel: 'Bash',
        code: `sudo docker stop frostbit-node
sudo docker start frostbit-node
sudo docker restart frostbit-node`,
      },
    ],
  },
  {
    id: 'node-mining-keystore',
    title: 'Miner Key Encryption and Manual Unlock',
    summary: 'Migrate a registered miner on Linux to an encrypted keystore with the native dex binary. Enter the passphrase at startup to unlock the same miner identity.',
    params: [
      { name: 'Startup', value: 'Linux dex release binary with keystore flags and an interactive terminal' },
      { name: 'Source file', value: 'Private regular file with one 64-character hexadecimal key' },
      { name: 'Plaintext cleanup', value: 'The node keeps the source by default. On Linux, opt in to cleanup after startup.' },
    ],
    sections: [
      {
        heading: 'Switch the key source and start the node',
        body: 'Stop the old instance and confirm it has exited. In the native dex binary, use `./dex --help` to check for `--keystore`, `--keystore-import-from`, and `--delete-keystore-import-source`. Replace the miner key FD argument with the keystore arguments. Keep the existing network configuration, peers, bootstrap mode, listen and advertised addresses, miner address, data directory, and `--resume=true`. Continue supplying the original FROST wrap key through its own FD when FROST is enabled.',
        codeLabel: 'Bash · Registered latejoin miner with FROST disabled',
        code: `MINER_ADDRESS='REPLACE_WITH_REGISTERED_0X_ADDRESS'
MINER_ENDPOINT='YOUR_PUBLIC_IPV4:19000'
./dex \\
  --config-dir /etc/dex/miner \\
  --peers /etc/dex/miner/peers.json \\
  --bootstrap-mode latejoin \\
  --advertise-addr "$MINER_ENDPOINT" \\
  --expected-address "$MINER_ADDRESS" \\
  --data-dir "/var/lib/dex/$MINER_ADDRESS" \\
  --resume=true \\
  --keystore /etc/dex/miner.v3.json \\
  --keystore-import-from /secure-import/miner.key \\
  --no-simulator`,
        bullets: [
          'Use private paths and create the keystore parent directory before startup. Set the source file to mode 0600. Use the actual configuration, address, endpoint, and data directory for the miner.',
          'On first import, enter the same passphrase twice in the terminal. The passphrase must be at least 12 bytes. The node writes the keystore with private permissions, decrypts it to verify the key, then starts. On later starts, enter the passphrase once.',
          'Manual unlock requires an interactive terminal. A regular systemctl start does not send the prompt to the terminal of the caller. When using manual unlock, arrange an operator for each startup and disable unattended restarts with Restart=no.',
          'Check synchronization, same-height block IDs, and public TCP and UDP reachability as described in [Quick Node Deployment](#docs_center/node-mining-deploy-join). Startup readiness and mining eligibility are separate checks.',
        ],
      },
      {
        heading: 'Optional cleanup after startup',
        body: 'After confirming that a separate offline backup can recover the miner key, add `--delete-keystore-import-source` after `--no-simulator` in the same Linux command. Keep both `--keystore` and `--keystore-import-from`. The node verifies that the keystore unlocks to the source key, waits until its listeners are ready, and syncs the keystore and its directory before deleting the specified plaintext file.',
        bullets: [
          'Keep the source and keystore paths under the control of root or the node account. Cleanup requires a private regular source file with a single hard link. If startup fails or the files fail verification, the source remains available.',
          'Fix the failure and retry the same command. An existing keystore unlocks before the node checks the source for cleanup. With the source already removed, the same command unlocks and starts normally.',
          'Cleanup covers the specified source path. Manage Docker-installed plaintext copies, backups, and snapshots separately. Keep a controlled recovery copy for registration or endpoint tools that take a private-key FD.',
        ],
      },
    ],
  },
  {
    id: 'node-mining-consensus-rewards',
    title: 'Consensus, Blocks, and Rewards',
    summary: 'An active miner participates in consensus and proposes a block when eligible. Not producing a recent block is not itself a failure; continuous correct participation is what matters.',
    params: [
      { name: 'Producer share', value: '10% of the block reward (plus distributable runtime fees) and any rounding remainder go to the block producer (effective at mainnet #245,000; previously 50%)' },
      { name: 'Active-miner share', value: 'The remaining 90% is shared equally by other active miners (effective at mainnet #245,000; previously 50%; slashing dividends follow the same rule)' },
      { name: 'Source of truth', value: 'Use on-chain block reward records and account activity' },
    ],
    sections: [
      { heading: 'Normal operation', bullets: ['The node continuously receives and validates transactions, blocks, and consensus messages.', 'It samples and votes each round, and builds, signs, and broadcasts a candidate when proposer-eligible.', 'Finalization commits state and distributes rewards, visible in explorer reward records.', 'An active miner that did not produce the block may still receive the active-miner share.'] },
      { heading: 'Evaluate returns and staking competition', body: 'Proposal eligibility is drawn via stake-weighted VRF from each active miner’s locked FB share, with a 20% effective weight cap per miner. Beyond base block rewards, active-miner shares, and the 0.01% spot taker fee share, winning a block proposal unlocks FrostBit’s built-in local sandwich and arbitrage engine to capture in-block spreads. Adding FB stake directly raises proposal frequency and potential returns, though real profitability still depends on total network stake, uptime, operating costs, and slashing risk over a meaningful period. See [Sandwich Bot and Arbitrage](#docs_center/node-mining-sandwich-arbitrage).' },
    ],
  },
  {
    id: 'node-mining-sandwich-arbitrage',
    title: 'Sandwich Bot and Arbitrage',
    summary: 'FrostBit includes a native, proposer-local sandwich and arbitrage engine: miners who win stake-weighted VRF proposals can legally capture in-block spot and perpetual spreads without reordering public transactions, turning MEV into an open competition to hold and stake FB.',
    params: [
      { name: 'Core flywheel', value: 'Higher FB stake share → higher VRF proposal rate → more sandwich/arbitrage opportunities (20% single-miner cap)' },
      { name: 'Markets covered', value: 'In-block spot and perpetual cross-order sandwiching + post-prefix 2–3 hop spot closed routes (best winner taken)' },
      { name: 'Order boundary', value: 'Public transactions keep their original relative order; private legs are ordinary limit orders' },
      { name: 'Key & fund isolation', value: 'Requires a separate arbitrage account distinct from the miner address; never touches miner stake' },
      { name: 'Private slot budget', value: 'Up to 100 reserved slots per block; every unused slot is backfilled with public transactions' },
    ],
    sections: [
      {
        heading: 'Why FrostBit supports sandwich bots natively: FB staking competition',
        body: 'On many chains, MEV leaks to opaque off-chain extraction networks without reinforcing native token demand. FrostBit brings orderly, rule-bounded in-block arbitrage directly into the validator client and ties execution rights to stake-weighted VRF block production, creating a transparent demand engine for FB.',
        bullets: [
          'Stake share drives proposal probability: in each proposal window, VRF eligibility uses `threshold = min(ExpectedProposers × min(minerStake / totalMinerStake, 0.20), 1)`, with default window expectations of 5 / 15 / 30 / 50 proposers. After meeting the 32 FB minimum, an active miner can top up locked FB on its hot identity at any time to increase its win rate.',
          '20% single-miner weight cap prevents centralization: capping effective stake share at 20% rewards larger stakers with materially higher proposal frequency while keeping competition spread across at least five independent miners.',
          'Volume → arbitrage profit → FB accumulation flywheel: higher spot and perpetual trading volume generates more crossed limit quotes and temporary imbalances. Because only the winning block proposer can run the local sandwich strategy for that height, miners have a direct economic incentive to acquire and stake more FB.',
        ],
      },
      {
        heading: 'Two built-in strategies and how execution works',
        body: 'The `arbitrage` engine runs strictly inside the local proposer process—it never submits transactions to the shared txpool and never broadcasts them independently. Once a miner becomes eligible to propose at a height, consensus builds the exact same ordered public prefix it would normally propose, runs one detached VM projection to record real orderbook traces, and pits two strategies against each other so only the global winner is signed:',
        bullets: [
          'Strategy 1 — In-block cross-order sandwiching (spot and perpetuals): inspects public limit orders in the ordered prefix that actually execute and rest at the front of their book (ignoring market orders, cancels/closes, and self-trades). For an earlier low ask and a later crossed high bid, it schedules `public ask → private BUY → public bid → private SELL`; for the reverse order, `public bid → private SELL → public ask → private BUY`. On perpetuals, leg one opens the position and leg two is an ordinary `is_close=true` IOC reduce-only order against the real book, leaving zero open position or resting order on success. Compatible opportunities across independent pairs are combined via a bounded 16-state beam search without overlapping one pair or reusing a maker.',
          'Strategy 2 — Post-prefix multi-hop closed routes (2–3 hop spot cycles): scans the projected orderbook snapshot right after the public prefix for 2-hop or 3-hop closed spot cycles with no hardcoded token list, automatically supporting dynamically created tokens.',
          'No wasted block capacity: consensus temporarily withholds at most 100 slots for private legs during projection and restores every unused slot with the untouched public suffix during final assembly—so a 3-leg strategy in a 5,000-tx block still packs 4,997 public transactions plus 3 private transactions.',
          'Single full-block preflight and clean fallback: consensus weaves the winning batch into the block, recomputes commitments, and runs one complete VM preflight (including protocol hooks and conservation audits). The candidate is published only if every private leg succeeds, fills in full against its exact intended makers, and meets `minProfitBps`; otherwise the proposer publishes the unchanged ordinary block.',
        ],
      },
      {
        heading: 'Protocol boundaries: order-preserving and fail-closed',
        body: 'Native sandwich support is intentionally bounded by consensus rules. Every private leg is a standard limit-order transaction validated identically by all nodes—there is no special VM bundle privilege.',
        bullets: [
          'Public order stays untouched: the engine never reorders, front-runs by reshuffling, or drops public prefix transactions. Private legs are inserted strictly between existing positions as limit orders bounded by each public maker’s signed limit price.',
          'Height and proposer binding: every private leg signs exact `target_height` and `only_proposer` (the only field referencing the miner address). Once a block is broadcast, peers can observe the opportunity, but cannot validly replay those signed legs at another height or under another proposer.',
          'Mandatory separate arbitrage account: `FromAddress`, balance sizing, nonces, fees, and signatures all use the independent arbitrage account. Startup fails closed if the derived arbitrage address matches the miner address—it never falls back to miner stake or miner funds.',
          'Closed public config schema: any private-key, seed, or password-like field placed under `Arbitrage` in `config.json` is rejected at startup so secrets cannot leak into shared config files.',
        ],
      },
      {
        heading: 'Configuration reference (config.json)',
        body: 'All strategy controls live under `Arbitrage` in the node-local `config.json` and contain no secrets. Omitted fields inherit defaults:\n\n| Field | Default | Meaning |\n| --- | --- | --- |\n| `enabled` | `false` | Enables the engine by default; can remain `false` and be turned on per process via `--enable-arbitrage` |\n| `txFee` | `"1000"` | Per-leg runtime fee in FB smallest units (minimum `"1000"`) |\n| `capitalBps` | `10000` | Max share of the arbitrage account’s spendable start-token balance per group in bps (`10000` = 100%, `5000` = 50%) |\n| `minProfitBps` | `0` | Minimum net return threshold in bps (1 bps = 0.01%), checked at quote time and again after full-block VM preflight |\n| `maxOrdersPerBook` | `64` | Maximum orders analyzed per book (`1..4096`) |\n| `maxCycleEvaluations` | `4096` | Per-block comparison budget (`1..1000000`), consumed round-robin across pairs so one busy pair cannot stall proposal time |',
        codeLabel: 'JSON · Example Arbitrage policy in config.json',
        code: `{
  "Arbitrage": {
    "enabled": true,
    "txFee": "1000",
    "capitalBps": 5000,
    "minProfitBps": 10,
    "maxOrdersPerBook": 64,
    "maxCycleEvaluations": 4096
  }
}`,
      },
      {
        heading: 'How to enable on a miner node',
        body: 'Generate a dedicated secp256k1 private key for the independent arbitrage account (never reuse the miner key), fund it with the starting trading assets you want the bot to deploy (such as `ETH.DAI`, `FB`, or target spot/perpetual quote tokens), and keep enough available FB to cover runtime fees for every leg.',
        codeLabel: 'Bash · Native Linux node with an independent key descriptor',
        code: `MINER_ADDRESS='REPLACE_WITH_REGISTERED_MINER_0X_ADDRESS'
ARBITRAGE_ADDRESS='REPLACE_WITH_INDEPENDENT_ARBITRAGE_0X_ADDRESS'
MINER_ENDPOINT='YOUR_PUBLIC_IPV4:19000'

exec 3</secure/miner.key
exec 4</secure/arbitrage-account.key
./dex \\
  --config-dir /etc/dex/miner \\
  --peers /etc/dex/miner/peers.json \\
  --bootstrap-mode latejoin \\
  --advertise-addr "$MINER_ENDPOINT" \\
  --expected-address "$MINER_ADDRESS" \\
  --data-dir "/var/lib/dex/$MINER_ADDRESS" \\
  --resume=true \\
  --private-key-fd 3 \\
  --enable-arbitrage \\
  --arbitrage-private-key-fd 4 \\
  --expected-arbitrage-address "$ARBITRAGE_ADDRESS" \\
  --no-simulator`,
        bullets: [
          'Pin the public address with `--expected-arbitrage-address`: startup aborts if the key derives a different address or collides with `--expected-address`.',
          'For official Docker image deployments, mount the separate arbitrage key read-only at `/run/secrets/dex-arbitrage/private_key` (mode `0600`) and pass `--enable-arbitrage` plus `--expected-arbitrage-address=<address>` to the node arguments; the container entrypoint opens it on its own file descriptor so the key never enters argv or environment variables.',
          'During coordinated protocol upgrades, keep `Arbitrage.enabled` disabled (and omit `--enable-arbitrage`) until the rolling upgrade completes.',
        ],
      },
      {
        heading: 'Accounting, capital management, and risks',
        bullets: [
          'Proceeds settle to the arbitrage account: once finalized, profits appear directly in the separate arbitrage account’s balances and explorer activity—there is no extra per-trade protocol subsidy.',
          'Account for FB fees on non-FB routes: routes can start and end in any token held by the arbitrage account. For FB routes, `minProfitBps` is net of leg runtime fees; for non-FB start tokens (such as `ETH.DAI`), `minProfitBps` measures native token ROI and does not convert the separate FB fee into that token—set a conservative threshold so thin spreads do not lose money after FB gas.',
          'Consensus competition: multiple eligible miners may propose in the same window; only the block that reaches finality executes its arbitrage batch, while non-finalized candidates consume no chain assets.',
          'Hot-wallet sizing: because the arbitrage key signs automatically in memory, isolate it from your miner hot key and long-term reward payout address, fund it only with working capital you are comfortable keeping online, and sweep accumulated profits periodically to cold storage.',
        ],
      },
    ],
  },
  {
    id: 'node-mining-operations',
    title: 'Daily Operations and Security',
    summary: 'Node miners continuously monitor synchronization, consensus, resources, and key safety to identify degrading trends before block production stops.',
    params: [
      { name: 'Healthy', value: 'Finalized height advances, peers are stable, latency matches the network, and validation errors do not persist' },
      { name: 'Resources', value: 'CPU, memory, free disk, disk latency, network, and log growth' },
      { name: 'Record', value: 'Height, state, resources, peer count, recent changes, incident start, and recovery time' },
    ],
    sections: [
      { heading: 'Checklist', bullets: ['Local finalized height and state agree with several trusted peers.', 'Peer count, consensus traffic, recent blocks, and transaction pool are healthy.', 'CPU, memory, disk, network, and file logs are not persistently saturated or growing abnormally.', 'Synchronization, storage flushes, conservation audit, and protocol workers have no persistent errors.', 'Stake, node hot address, and reward recipient remain correct.'] },
      { heading: 'Offline grace period for active miners', bullets: [
        'The chain records the first height H with sufficient offline evidence. The grace period is 17,280 blocks, about 24 hours at five seconds per block. From H + 17,280 onward, removal from the active set still requires sufficient offline evidence at that time. The block count stops advancing when the chain stops producing blocks.',
        'A verified signed response or a finalized block produced by the miner clears the offline starting height. An unknown status or too few samples can neither clear it nor trigger removal on its own. Check synchronization, signed responses, and on-chain miner status together.',
        'Offline removal does not slash the stake. See [Mining Exit and Incident Response](#docs_center/node-mining-exit-incident) for release conditions and remaining vault duties.',
      ] },
      { heading: 'Security baseline', body: 'Restrict service exposure, keep offline backups of configuration and key material, run with least privilege, and record changes. Never bypass signature, state-root, VRF, frontier, or block validation.' },
      { heading: 'Restart a node that uses a keystore', body: 'Plan for an operator to enter the passphrase at each startup and launch the process with an interactive terminal. See [Miner Key Encryption and Manual Unlock](#docs_center/node-mining-keystore) for the native startup command.' },
    ],
  },
  {
    id: 'node-mining-maintenance',
    title: 'Upgrades, Backups, and Host Migration',
    summary: 'Preserve identity and data continuity during upgrades, and stop the old instance before migration. Configuration, keys, database recovery, and FROST signing state have distinct requirements; do not resume signing from an old snapshot.',
    params: [
      { name: 'Preserve', value: 'Version, public configuration, miner and reward addresses, key material, data volume, and startup arguments' },
      { name: 'For FROST', value: 'Keep the original wrap key, encrypted shares, and latest nonce state together' },
      { name: 'Runtime rule', value: 'Only one instance may sign for an identity; keep --resume=true on restart' },
    ],
    sections: [
      { heading: 'Backup inventory', body: `| Material | Purpose and storage |
| --- | --- |
| Miner address, fixed reward address, version, and image ID | Check recovered identity and registration; record public metadata separately |
| config/runtime and startup arguments | Restore the same chain ID, genesis trust set, endpoint, and directories; record configuration version |
| Node private key and FROST wrap key | Store offline or in an independent trusted key service with restricted access; never upload in logs or support tickets |
| Encrypted miner keystore and passphrase | Back up the keystore offline and store the passphrase separately. Verify that the backup unlocks and derives the same miner address. |
| Complete persistent data volume | Take a consistent copy after writes stop, including local encrypted FROST shares and nonce state |
| Logs and maintenance records | Establish incident timing; remove sensitive data before sharing |` },
      { heading: 'Built-in updates for native Linux nodes', bullets: [
        'Run ./dex --help to check for --auto-update. On supported builds, checks run in the background every ten minutes by default. A candidate must come from an official immutable GitHub Release and match the chain, platform, protocol, and database requirements. Verification requires a GitHub CLI with gh release verify-asset. The current version stays running if no compatible release can be verified.',
        'A node exits on its own for an update only when it verifies that its systemd service restarts after exit code 75 and the node does not use --keystore. A manually started node or a node using a keystore continues running until a clean shutdown. The update takes effect on the next startup, when manual unlock still requires the operator to enter the passphrase in a terminal.',
        'The new version is confirmed only after listener, chain progress, and persisted state checks pass. If the candidate fails, the next launch through the original entry point returns to the previously confirmed version. --auto-update=false disables new checks while keeping the confirmed cached version available. Follow the mainnet announcement for coordinated protocol upgrades.',
      ] },
      { heading: 'Planned upgrade for digest-pinned Docker nodes', bullets: [
        'Read the mainnet upgrade instructions and check chain parameters, database compatibility, and migration requirements. Record the current image ID, configuration version, finalized height, and matching block ID.',
        'Pull the new digest-pinned image from the official release and review its upgrade notes while the current node keeps running. Do not replace the published digest with a locally built candidate tag.',
        'Stop this node and confirm the process exits before saving a consistent data copy and configuration. Do not stop all miners together.',
        'After the old container is stopped and backed up, `sudo docker rm frostbit-node` may release its name, but never add -v. frostbit-node up intentionally rejects an image different from the original deployment and is not an upgrade command. Follow the target release migration procedure, preserving the identity, secrets, named volume, and --resume=true; never delete intent state to bypass the guard.',
        'Verify logs, endpoint reachability, synchronized height, same-height block IDs, miner status, and FROST workers before upgrading another node.',
        'After a failed upgrade, stop the new instance and preserve errors. Revert the executable only if it supports the current data format; do not overwrite data with the pre-upgrade database.',
      ], codeLabel: 'Bash · Read-only records before stopping', code: `sudo docker inspect --format '{{.Image}}' frostbit-node
sudo docker inspect --format '{{json .Mounts}}' frostbit-node
sudo docker logs --tail 100 frostbit-node` },
      { heading: 'Host migration and recovery', bullets: [
        'Check the new host against SSD ≥ 1.5 TB and the other requirements, then prepare the same version, configuration, and key access method.',
        'Stop the old instance and disable its startup path to prevent automatic restart. Copy the latest complete, consistent volume from that stopped instance before starting the replacement.',
        'The private key must derive the same address used by --expected-address, the data directory, and registration. Do not randomly regenerate an existing FROST wrap key.',
        'Restore the miner keystore and unlock it with the same passphrase. For FROST, use the original wrap key and a consistent data backup containing the latest shares and nonce state. See [Miner Key Encryption and Manual Unlock](#docs_center/node-mining-keystore).',
        'Keep the registered public endpoint reachable where possible. If it changes, verify the current chain-supported update process first; changing advertise-addr alone does not change registration.',
        'Repeat the synchronization acceptance checks. Do not register or stake again, and never restart the old host as a second signer for the same identity.',
      ] },
      { heading: 'Never roll back FROST nonces', body: 'Nonce usage records are local signing safety state. Resuming from an older disk or cloud snapshot can reuse a nonce. Even a verified chain checkpoint cannot replace missing local shares or nonce records. If you cannot prove the copy is the latest consistent state after signing stopped, keep signing disabled and follow the DKG / key-transition maintenance process. Repeatedly restoring old snapshots is not a recovery method. Neither keys alone nor a database alone constitutes a complete FROST backup.' },
      { heading: 'Low disk space', body: 'Identify the data mount and database versus log usage, then expand the SSD or use supported history-retention settings. Do not delete StateDB, FROST data, nonce records, or live WAL / SST files; do not run Docker volume prune against node volumes. After expansion, check filesystem capacity, writes, and advancing finalized height.' },
    ],
  },
  {
    id: 'node-mining-sync-slow',
    title: 'Lagging Sync and Slow Blocks',
    summary: 'A small lag usually catches up automatically. Deep lag may use checkpoint-first state synchronization before batch catch-up. Slow blocks require separating network-wide delay from one node’s resources.',
    params: [
      { name: 'Small lag', value: 'Watch the gap shrink; avoid repeated restarts' },
      { name: 'Deep lag', value: 'Inspect sync mode, anchor, target, frontier, and checkpoint progress' },
      { name: 'Danger', value: 'Frozen height, root mismatch, repeated validation failure, or disagreement among trusted peers' },
    ],
    sections: [
      { heading: 'Investigation order', bullets: ['Compare several trusted nodes to distinguish local lag from network-wide slow production.', 'Inspect peer connectivity, sync stage, target height, and whether the gap is shrinking.', 'Check CPU, memory, disk latency, free space, network, and recent configuration changes.', 'For periodic slow blocks, inspect funding, liquidation, rent, audit, and flush timing.', 'Preserve recent-block, BlockTrace, and resource data before rate limiting, repair, or restart.'] },
      { heading: 'Recovery rule', body: 'Synchronization must use quorum-backed frontier data and full block validation. Never force state from an arbitrary peer, delete the database, lower consensus thresholds, or force a reorganization for superficial progress.' },
    ],
  },
  {
    id: 'node-mining-exit-incident',
    title: 'Mining Exit and Incident Response',
    summary: 'Request exit on the miner host, then track finalized confirmation, locked principal and custody duties. The protocol returns the remaining stake once release conditions are met.',
    params: [
      { name: 'Exit command', value: 'frostbit-node exit on the miner host; frostbit-node status for read-only queries' },
      { name: 'Release', value: 'At least 100 blocks after the exit height; custody may extend the lock' },
      { name: 'Signing identity', value: 'The miner hot identity; a separate payout address cannot sign the exit' },
    ],
    sections: [
      { heading: 'Use the page to observe and the miner host to act', body: 'Miner status & guide shows public chain state, exit progress and custody responsibilities without a connected wallet. Join, exit and endpoint changes use the miner command line. The page does not receive miner keys, sign transactions or pause/restart servers. An unavailable status query cannot establish that duties have ended.' },
      { heading: '1. Check identity and outstanding duties', bullets: [
        'Run sudo ./frostbit-node status. Verify the hot address, chain ID, fixed payout address, locked FB and current or transitional vault membership. The query does not open a private key.',
        'Use a release image and node supporting local miner RPC. No Explorer is required. Replacing the wrapper alone does not add commands to an older image. Keep enough available FB for the exit fee.',
        'An active DKG session or handover may block exit. A serving committee member who leaves mining can still have custody duties and protected stake.',
      ] },
      { heading: '2. Submit exit and verify finalized success', bullets: [
        'The exit command signs on the miner host, saves the signed transaction before submission, and waits for confirmation. It does not pause consensus or stop the process.',
        'Submission alone is not success. Retain the TxID and original journal; after a timeout, rerun the same exit command to reconcile or resend the same transaction without replacing its nonce.',
        'Exit code 2 means pending and 1 means an error. For code 0, also inspect outcome. The status command supports --json for automation.',
      ], codeLabel: 'Bash · Run on the intended miner host', code: `sudo ./frostbit-node status
sudo ./frostbit-node exit --wait=2m
sudo ./frostbit-node status --watch --wait=2m` },
      { heading: '3. Follow principal release and handover', bullets: [
        'The earliest release is at finalized height H + 100. Current custody membership and unfinished protected handovers can extend the lock. Term expiry, an empty vault or a confirmed mining exit does not by itself end custody.',
        'The protocol returns the actual remaining stake automatically to the fixed payout address. No separate claim transaction is needed. Check the recipient balance and the hot address mining lock; zero locked stake alone does not prove a historical refund.',
        'After finalized exit, a miner with no custody or other duties need not stay online merely for the freeze period. mining_and_custody_clear only checks mining and custody, not every service role.',
        'Keep vault signing services, original shares and current nonce state available through the actual handover. Complete witness and Guardian duties separately before stopping their services.',
      ] },
      { heading: 'Incident response', body: 'If a node hot key may be compromised, isolate the instance and prevent further signing. Preserve evidence and compare state with several trusted peers. Use verified checkpoints or documented repair procedures; do not delete data, force a reorg or overwrite a live database with an old backup.' },
    ],
  },
  {
    id: 'faq',
    title: 'FAQ and Troubleshooting',
    summary: 'Locate the original operation and stage before retrying. Refreshing a read, resubmitting proof, and making another payment are different actions.',
    params: [
      { name: 'First step', value: 'Save DEX transaction ID, request ID, and external hash' },
      { name: 'Unknown result', value: 'Inspect the original record before creating another request' },
      { name: 'DEX fees', value: 'Runtime fees use available FB, not an external-wallet balance' },
    ],
    sections: [
      {
        heading: 'Wallets, networks, and fees',
        body: '| Symptom | Check | Next action | Retry condition |\n| --- | --- | --- | --- |\n| Wallet absent / no account | Extension enabled, unlocked, and allowed on this site | Connect the correct wallet and verify its address | Reconnect after handling any existing signing popup |\n| Wrong network / recipient | Wallet network, selected chain, full recipient | Switch before signing; inspect the original transaction if sent | Switching networks does not undo a payment |\n| Token decimals unavailable or changed | Contract, selected external wallet, and network | Identify again and review raw units; do not guess decimals | After a successful read if nothing was submitted |\n| Balance exists but fees are insufficient | Available FB, frozen funds, external currency / resources | Fund the fee balance required for this operation | After confirming failure or no submission |\n| Rejected prompt / network timeout | Wallet activity and DEX or external transaction ID | Determine whether it was actually sent | Only after no submission or confirmed failure |',
      },
      {
        heading: 'Deposits, withdrawals, and refunds',
        body: '| Symptom | Check | Next action | Retry condition |\n| --- | --- | --- | --- |\n| External payment succeeded, no DEX credit | BTC txid/vout or deposit event, then DEX request | Inspect witnessing, deadline, and disputes | Reuse original proof only when failure is confirmed and the page allows it; do not pay again |\n| No automatic BTC request | Watch registration, expiry, and mining time | Report txid/vout manually if watching was unavailable; retain evidence for watch errors | Do not resubmit if a request already exists |\n| Approval succeeded, no deposit event | Whether the transaction was only token approval | Continue the original contract deposit flow | First confirm no deposit transaction was already sent |\n| Withdrawal remains SIGNED | Original step two, Vault state, or BTC txid | Claim with an account-chain wallet or check BTC broadcast | Continue the existing withdrawal; do not request another debit |\n| External claim failed or unchecked | Original hash, Vault execution, and signing epoch | Fix fees or network; restore unavailable RPC reads | Retry the same claim only if unexecuted and the signature remains valid |\n| Cancellation failed | Whether Claim / SIGNING already started | Continue signing and claiming if Claim won the race | Only a queued, unclaimed request can still cancel; clicking is not a refund guarantee |',
      },
      {
        heading: 'Balances, rent, and transaction results',
        body: '| Symptom | Check | Next action | Retry condition |\n| --- | --- | --- | --- |\n| Available balance below total | Frozen orders, margin, stake, and activity | Reconcile fills and remaining quantity; manage the relevant order or position | Wait for final release before spending the balance |\n| Rent warning / cancelled orders | Rent status, recycle height, and required funding in Account | Add the required FB before cleanup starts. If cleanup is in progress, stop funding the address and check its activity history | Confirm rent status and spendable FB first |\n| Failed DEX transaction / nonce error | Receipt, active wallet account, and earlier pending transactions | Correct funds, fees, or parameters. For a nonce conflict, check the earlier transaction and refresh wallet network activity before retrying | Check the original receipt and any runtime fee before retrying |\n| Position remains after Close | Close transaction, fills, and remaining position | Distinguish pending, partial execution, and failure | Inspect the previous request before acting on the remainder |',
      },
      {
        heading: 'If further investigation is needed',
        body: 'Provide network, account address, DEX transaction ID, request ID, external hash, asset, amount, current state, and full error. Screenshots can help explain the error, but exclude private keys, seed phrases, passwords, and wallet backups.',
      },
    ],
  },
  {
    id: 'glossary',
    title: 'Glossary',
    summary: 'Definitions of the terms used throughout the explorer and documentation.',
    params: [
      { name: 'Finalized block', value: 'A block accepted as the authoritative chain state' },
      { name: 'Order book', value: 'The currently executable set of buy and sell orders' },
      { name: 'Slippage', value: 'The difference between expected and actual execution price' },
      { name: 'Funding', value: 'Periodic value transfer between perpetual longs and shorts' },
      { name: 'Liquidation', value: 'Protocol-driven position closure when risk is too high' },
      { name: 'Vault', value: 'A distributed custody and signing unit for cross-chain assets' },
    ],
    sections: [
      { heading: 'Additional terms', bullets: ['Nonce: per-account sequence number used to prevent duplicate execution.', 'Witness: participant that observes and verifies cross-chain events.', 'Checkpoint: certified state snapshot used as a deep-sync trust anchor.', 'State root: commitment to the authoritative execution state.'] },
    ],
  },
]

export { englishTreeTitles } from './meta.js'
