# Security Policy

## Status

TillCredit is **unaudited testnet software**. Do not use it with real funds. The indexer is
a read-only projection of on-chain events. The contracts are always the source of truth.

## Reporting a vulnerability

Please **do not open a public issue**. Report privately through
[GitHub Security Advisories](https://github.com/Tillcredit/tillcredit-indexer/security/advisories/new).
Include:

- the affected component (ingest, decoder, store, API, demo onboarding),
- steps to reproduce, and the impact,
- any suggested fix.

We aim to acknowledge reports within 72 hours and to agree on a disclosure date with you.

## Scope

In scope:

- SQL injection, authentication or CORS bypass, or denial of service in the API
- event decoding errors that misreport balances or debts
- ways to drain or abuse the testnet `/v1/demo/onboard` endpoint beyond one onboarding per address
- secret handling (`DEMO_*_SECRET`) in code, logs or images

Out of scope:

- the TUSDC test asset having no value
- Soroban RPC or Stellar network issues

Report contract vulnerabilities in
[tillcredit-contracts](https://github.com/Tillcredit/tillcredit-contracts/security/advisories/new).
