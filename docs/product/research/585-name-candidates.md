# Coined Name Candidates: Availability Matrix (Issue #585)

**Status:** research memo. It decides nothing.
**Lookups run:** 2026-12-30 (UTC)
**Issue:** #585 (parent: #460)
**Context:** `docs/product/research/460-naming-discoverability.md` §5 Option B (candidate name directions) and `docs/product/positioning-strategy.md` §3 (rename decision gate).

## 0. What this memo is, and what it is not

This memo inventories 5 coined-name candidates. Each candidate ran through the same availability checks: three domains, GitHub, the Go module path, Homebrew, and trademark records. The facts are here so the #586 rename gate can be evaluated against them.

The memo decides nothing. It does not pick a name, rank the candidates, or recommend a route. It registers nothing, buys nothing, and changes no code. It also does not open the "Dippin" question; #460 covers that name.

The candidates cover five of the six name directions in `460-naming-discoverability.md` §5B. Direction 5 ("worktree family") is not screened because it is descriptive and collides with git terminology. Every lookup below ran on 2026-12-30 (UTC) from this checkout. A cell that did not answer says so and records what was tried.

## How to read the cells

| Check | Command | Reading |
|---|---|---|
| Domain | `curl -sL -o /dev/null -w '%{http_code}' https://rdap.org/domain/<name>.<tld>` | `404` = no RDAP record, likely available. `200` = registered (registrar and expiry come from the RDAP body). |
| GitHub handle | `gh api -i users/<name>` | `200` = handle taken by a user or an organization (GitHub shares one namespace). `404` = free. |
| GitHub organization | `gh api -i orgs/<name>` | `200` = organization exists. `404` = not an organization. |
| GitHub repository | `gh api -i repos/2389-research/<name>` | `404` = free under the 2389-research org. |
| Go module | `curl -s https://proxy.golang.org/github.com/2389-research/<name>/@v/list` | `404` = the proxy has no versions for that module path. |
| Homebrew core formula | `curl -s https://formulae.brew.sh/api/formula/<name>.json` | `404` = no core formula with that name. |
| Homebrew core cask | `curl -s https://formulae.brew.sh/api/cask/<name>.json` | `404` = no core cask with that name. |
| 2389 tap formula | `gh api repos/2389-research/homebrew-tap/contents/Formula` | lists the tap formulas. The tap had 19 formula files on 2026-12-30 and none of the five names is present. |
| USPTO | `web_search`, then `https://tmsearch.uspto.gov/search/search-results?q=<name>` | see §4. The official search is a web app behind an AWS WAF challenge, so a human opens the URL. |
| EUIPO | `web_search`, then `https://euipo.europa.eu/eSearch/#basic/1+1+1+1/100+100+100+100/<name>` | see §4. eSearch did not answer from this host. |

Notes on reading the cells:

- An RDAP `404` is evidence, not a hold on the name. Anyone can register the name before the gate decides.
- `rdap.org` answers HTTP 429 when a burst of queries arrives. Every 429 was retried until it answered, so no cell reports a 429.
- Sanity check on 2026-12-30: `google.dev` returns 200, and `zzqqxxyy9x8.dev` and `zzqqxxyy9x8.ai` return 404. The 404 shape does mark an unregistered name.
- Not checked: the npm package namespace, which `460-naming-discoverability.md` §5B lists among the availability criteria. This memo screens domains, GitHub, the Go module path, Homebrew and trademarks only.
- For brevity a cell's command drops `gh api`'s `-i` (the response header); the reading in the cell notes the status it returned.

## 1. Summary

| Candidate | Direction (460 §5B) | .com | .dev | .ai | GitHub handle | GitHub repo | Go module | Homebrew | Trademark picture |
|---|---|---|---|---|---|---|---|---|---|
| **Conduro** | 1: orchestration + budget/ledger | registered | likely available | registered | taken (organization) | free | free | free | no USPTO record found (EUIPO inconclusive); Heraeus claims "Conduro®" in electronics materials |
| **Relvo** | 2: pipeline / relay / route | registered | likely available | registered | taken (user) | free | free | free | no USPTO record found (EUIPO inconclusive); Canadian classes 9/25/35/41/42 application pending |
| **Pravon** | 3: short invented CVC/CVCV word | registered | likely available | registered | taken (user) | free | free | free | US application 50121976 live in class 16; no class 9/42 US record found (EUIPO inconclusive) |
| **Ducen** | 4: Latin *ducere*, to lead or steer | registered | registered | likely available | taken (user) | free | free | free | no USPTO record found (EUIPO inconclusive); active software-services brand uses the name |
| **Keelson** | 6: nautical / keel metaphor | registered | registered | registered | taken (user) | free | free | free | US class 42 mark cancelled in 2018; other-class marks reported on third-party mirrors, live status unverified (EUIPO inconclusive) |

Facts that hold for all five candidates:

- Every `.com` is registered.
- Every GitHub handle is taken: one as an organization, four as users.
- No `2389-research/<name>` repository exists, and no Go module exists at `github.com/2389-research/<name>`.
- No Homebrew core formula, core cask, or 2389 tap formula uses the name.
- No class 9/42 USPTO registration turned up in the web searches for any candidate.
- The EUIPO cells are inconclusive (see §4).

## 2. Candidate detail

### 2.1 Conduro

**Direction:** orchestration + budget/ledger (460 §5B direction 1).
**Rationale:** "conduct" (a conductor leads and keeps the beat) fused with "durable"; it reads as orchestration kept under control.
**Risk:** the company name Conduro Ltd (UK, conduro.eu) and the `conduro` GitHub organization already exist, and Heraeus claims "Conduro®" in electronics materials; a clearance search would need a lawyer.

| Check | Result | Date (UTC) | Command / URL |
|---|---|---|---|
| `.com` | 200, registered: IONOS SE, expires 2027-10-24 | 2026-12-30 | `curl -sL https://rdap.org/domain/conduro.com` |
| `.dev` | 404, likely available | 2026-12-30 | `curl -sL -o /dev/null -w '%{http_code}' https://rdap.org/domain/conduro.dev` |
| `.ai` | 200, registered: NameCheap, Inc., expires 2028-12-14 | 2026-12-30 | `curl -sL https://rdap.org/domain/conduro.ai` |
| GitHub handle | 200, taken: organization `conduro` (created 2020-10-11, blog `https://condu.ro`) | 2026-12-30 | `gh api users/conduro` |
| GitHub organization | 200, organization exists | 2026-12-30 | `gh api orgs/conduro` |
| GitHub repository | 404, free | 2026-12-30 | `gh api repos/2389-research/conduro` |
| Go module | 404, no versions | 2026-12-30 | `curl -s https://proxy.golang.org/github.com/2389-research/conduro/@v/list` |
| Homebrew formula | 404, no core formula | 2026-12-30 | `curl -s https://formulae.brew.sh/api/formula/conduro.json` |
| Homebrew cask | 404, no core cask | 2026-12-30 | `curl -s https://formulae.brew.sh/api/cask/conduro.json` |
| 2389 tap formula | absent | 2026-12-30 | `gh api repos/2389-research/homebrew-tap/contents/Formula` |
| USPTO | no record found by web search. A Heraeus datasheet marks "Conduro®" as a Heraeus trademark in electronics materials. Clearance for class 9/42 is unverified | 2026-12-30 | queries below; `https://tmsearch.uspto.gov/search/search-results?q=conduro` |
| EUIPO | inconclusive, see §4 | 2026-12-30 | queries below; `https://euipo.europa.eu/eSearch/#basic/1+1+1+1/100+100+100+100/conduro` |

USPTO web searches (2026-12-30): `"Conduro" trademark USPTO`; `"Conduro" software company`; `"CONDURO" trademark trademarkia OR furm OR markinton`.
The Heraeus trademark claim came from a Heraeus datasheet (HTTP 200 on 2026-12-30): `https://www.heraeus-electronics.com/dam/jcr%3Aca6552d7-02b0-40c0-9001-8cb70866516e/factsheet-maxsoft-2.pdf`.
EUIPO web searches (2026-12-30): `"Conduro" EUIPO trademark OR "EU trade mark"`. The one hit was a 2002 Swiss opposition decision that names an international registration CONDURO (IR 741 532, Conduro Verbindungstechnik GmbH), HTTP 200 on 2026-12-30: `https://www.fedlex.admin.ch/filestore/fedlex.data.admin.ch/eli/fga/2002/719/de/pdf-a/fedlex-data-admin-ch-eli-fga-2002-719-de-pdf-a.pdf`.

### 2.2 Relvo

**Direction:** pipeline / relay / route (460 §5B direction 2).
**Rationale:** a two-syllable blend of relay and velocity; it names flow without using a dictionary word.
**Risk:** a live Canadian application (RELVO & DESIGN, 2483720) covers classes 9, 25, 35, 41 and 42 (class 9 is a downloadable mobile app), and a Spanish class 35 application exists; the trademark picture is not clean.

| Check | Result | Date (UTC) | Command / URL |
|---|---|---|---|
| `.com` | 200, registered: Porkbun LLC, expires 2027-11-22 | 2026-12-30 | `curl -sL https://rdap.org/domain/relvo.com` |
| `.dev` | 404, likely available | 2026-12-30 | `curl -sL -o /dev/null -w '%{http_code}' https://rdap.org/domain/relvo.dev` |
| `.ai` | 200, registered: NameCheap, Inc., expires 2027-10-16 | 2026-12-30 | `curl -sL https://rdap.org/domain/relvo.ai` |
| GitHub handle | 200, taken: user `Relvo` (created 2020-07-21) | 2026-12-30 | `gh api users/relvo` |
| GitHub organization | 404, not an organization | 2026-12-30 | `gh api orgs/relvo` |
| GitHub repository | 404, free | 2026-12-30 | `gh api repos/2389-research/relvo` |
| Go module | 404, no versions | 2026-12-30 | `curl -s https://proxy.golang.org/github.com/2389-research/relvo/@v/list` |
| Homebrew formula | 404, no core formula | 2026-12-30 | `curl -s https://formulae.brew.sh/api/formula/relvo.json` |
| Homebrew cask | 404, no core cask | 2026-12-30 | `curl -s https://formulae.brew.sh/api/cask/relvo.json` |
| 2389 tap formula | absent | 2026-12-30 | `gh api repos/2389-research/homebrew-tap/contents/Formula` |
| USPTO | no US record found by web search | 2026-12-30 | queries below; `https://tmsearch.uspto.gov/search/search-results?q=relvo` |
| EUIPO | inconclusive, see §4. Non-EU registers show activity: CIPO 2483720 and OEPM M-4324434 | 2026-12-30 | queries below; `https://euipo.europa.eu/eSearch/#basic/1+1+1+1/100+100+100+100/relvo` |

USPTO web searches (2026-12-30): `"Relvo" trademark software`; `"RELVO" USPTO trademark`.
EUIPO web searches (2026-12-30): `"Relvo" EUIPO trademark OR "EU trade mark"`.
Records found outside the USPTO and EUIPO, 2026-12-30:
- CIPO 2483720, RELVO & DESIGN, applicant Relvo Entertainment Inc. (Calgary), filed 2026-06-23, status LIVE/APPLICATION/Awaiting Examination, classes 9, 25, 35, 41, 42: `https://ised-isde.canada.ca/cipo/trademark-search/2483720`.
- OEPM M-4324434, Relvo, filed 2025-06-17, status En tramitación, class 35: `https://www.empresia.es/distintivo/relvo/oepm/m-4324434/`.

### 2.3 Pravon

**Direction:** short invented CVC/CVCV word (460 §5B direction 3).
**Rationale:** a two-syllable invented word in the Trino/Vercel shape, spelled as it sounds, with no dictionary meaning to fight.
**Risk:** a live US application (serial 50121976, class 16, filed 2026-09-22) already exists, and the name is in use in the Czech Republic and India.

| Check | Result | Date (UTC) | Command / URL |
|---|---|---|---|
| `.com` | 200, registered: GoDaddy Online Services Cayman Islands Ltd., expires 2027-01-27 | 2026-12-30 | `curl -sL https://rdap.org/domain/pravon.com` |
| `.dev` | 404, likely available | 2026-12-30 | `curl -sL -o /dev/null -w '%{http_code}' https://rdap.org/domain/pravon.dev` |
| `.ai` | 200, registered: GoDaddy.com, LLC, expires 2028-03-29 | 2026-12-30 | `curl -sL https://rdap.org/domain/pravon.ai` |
| GitHub handle | 200, taken: user `pravon` (created 2013-04-10, 2 public repos) | 2026-12-30 | `gh api users/pravon` |
| GitHub organization | 404, not an organization | 2026-12-30 | `gh api orgs/pravon` |
| GitHub repository | 404, free | 2026-12-30 | `gh api repos/2389-research/pravon` |
| Go module | 404, no versions | 2026-12-30 | `curl -s https://proxy.golang.org/github.com/2389-research/pravon/@v/list` |
| Homebrew formula | 404, no core formula | 2026-12-30 | `curl -s https://formulae.brew.sh/api/formula/pravon.json` |
| Homebrew cask | 404, no core cask | 2026-12-30 | `curl -s https://formulae.brew.sh/api/cask/pravon.json` |
| 2389 tap formula | absent | 2026-12-30 | `gh api repos/2389-research/homebrew-tap/contents/Formula` |
| USPTO | serial 50121976, PRAVON, standard character mark, class 16 (printed comics, posters, printed trading cards and similar goods), filed 2026-09-22, status LIVE/APPLICATION/Awaiting Examination. No class 9/42 US record found | 2026-12-30 | `https://tsdr.uspto.gov/statusview/sn50121976`; `https://tmsearch.uspto.gov/search/search-results?q=pravon` |
| EUIPO | inconclusive, see §4 | 2026-12-30 | queries below; `https://euipo.europa.eu/eSearch/#basic/1+1+1+1/100+100+100+100/pravon` |

USPTO web searches (2026-12-30): `"Pravon" trademark`; `tsdr 50121976 PRAVON owner class goods services`.
EUIPO web searches (2026-12-30): `"Pravon" EUIPO trademark OR "EU trade mark"`.
Other records, 2026-12-30: PRAVON SPAS, Uniroyal Pharmaceuticals Limited, India, filed 2002-12-24 (`https://www.companyvakil.com/trademarksearch/PRAVON-SPAS/1010689`); pravon.cz, a Czech legal-AI service (`https://pravon.cz/`).

### 2.4 Ducen

**Direction:** Latin *ducere*, "to lead, to steer" (460 §5B direction 4).
**Rationale:** the Latin verb behind "conduct" and "duke", cut to five letters and clear from sound.
**Risk:** Ducen is an active software-services brand (Ducen It, now part of Orion Innovation) and an Indian company name, so the name is already in use in the software market.

| Check | Result | Date (UTC) | Command / URL |
|---|---|---|---|
| `.com` | 200, registered: Alibaba Cloud Computing (Beijing) Co., Ltd., expires 2027-04-17 | 2026-12-30 | `curl -sL https://rdap.org/domain/ducen.com` |
| `.dev` | 200, registered: Name.com, Inc., expires 2027-12-10 | 2026-12-30 | `curl -sL https://rdap.org/domain/ducen.dev` |
| `.ai` | 404, likely available | 2026-12-30 | `curl -sL -o /dev/null -w '%{http_code}' https://rdap.org/domain/ducen.ai` |
| GitHub handle | 200, taken: user `ducen` (created 2013-12-20, 2 public repos) | 2026-12-30 | `gh api users/ducen` |
| GitHub organization | 404, not an organization | 2026-12-30 | `gh api orgs/ducen` |
| GitHub repository | 404, free | 2026-12-30 | `gh api repos/2389-research/ducen` |
| Go module | 404, no versions | 2026-12-30 | `curl -s https://proxy.golang.org/github.com/2389-research/ducen/@v/list` |
| Homebrew formula | 404, no core formula | 2026-12-30 | `curl -s https://formulae.brew.sh/api/formula/ducen.json` |
| Homebrew cask | 404, no core cask | 2026-12-30 | `curl -s https://formulae.brew.sh/api/cask/ducen.json` |
| 2389 tap formula | absent | 2026-12-30 | `gh api repos/2389-research/homebrew-tap/contents/Formula` |
| USPTO | no US record found by web search | 2026-12-30 | queries below; `https://tmsearch.uspto.gov/search/search-results?q=ducen` |
| EUIPO | inconclusive, see §4 | 2026-12-30 | queries below; `https://euipo.europa.eu/eSearch/#basic/1+1+1+1/100+100+100+100/ducen` |

USPTO web searches (2026-12-30): `"Ducen" trademark software`; `"DUCEN" USPTO trademark serial`.
EUIPO web searches (2026-12-30): `"Ducen" EUIPO trademark OR "EU trade mark"`.
Other records, 2026-12-30: Ducen It Private Limited (Chennai, incorporated 2005-02-22), registered class 42 mark 1594848 for the word "Sryas" (`https://www.quickcompany.in/trademarks/1594848-sryas`); Ducen is now an Orion Innovation brand (`https://www.linkedin.com/company/ducen`). Neither is a trademark for the word DUCEN in class 9/42.

### 2.5 Keelson

**Direction:** nautical / conductor metaphor (460 §5B direction 6).
**Rationale:** the keelson is the timber that ties a ship's keel to the frames, a load-bearing spine for the whole build.
**Risk:** it is a dictionary word with real use outside software, all three TLDs are registered, and marks exist in other classes.

| Check | Result | Date (UTC) | Command / URL |
|---|---|---|---|
| `.com` | 200, registered: Network Solutions, LLC, expires 2027-04-17 | 2026-12-30 | `curl -sL https://rdap.org/domain/keelson.com` |
| `.dev` | 200, registered: CloudFlare, Inc., expires 2028-01-21 | 2026-12-30 | `curl -sL https://rdap.org/domain/keelson.dev` |
| `.ai` | 200, registered: GoDaddy.com, LLC, expires 2028-03-09 | 2026-12-30 | `curl -sL https://rdap.org/domain/keelson.ai` |
| GitHub handle | 200, taken: user `keelson` (created 2012-11-22, 10 public repos) | 2026-12-30 | `gh api users/keelson` |
| GitHub organization | 404, not an organization | 2026-12-30 | `gh api orgs/keelson` |
| GitHub repository | 404, free | 2026-12-30 | `gh api repos/2389-research/keelson` |
| Go module | 404, no versions | 2026-12-30 | `curl -s https://proxy.golang.org/github.com/2389-research/keelson/@v/list` |
| Homebrew formula | 404, no core formula | 2026-12-30 | `curl -s https://formulae.brew.sh/api/formula/keelson.json` |
| Homebrew cask | 404, no core cask | 2026-12-30 | `curl -s https://formulae.brew.sh/api/cask/keelson.json` |
| 2389 tap formula | absent | 2026-12-30 | `gh api repos/2389-research/homebrew-tap/contents/Formula` |
| USPTO | serial 78633786, KEELSON, class 42 (web development software services), Advanced Tel, Inc., registered 2007-11-27, CANCELLED - SECTION 8 as of 2018-06-29. A mark 75122396 (Keelson Partners, insurance and financial services) and a building-materials mark 99794486 are reported on third-party mirrors; their live status was not read off either registry. No live class 9/42 record found | 2026-12-30 | `https://furm.com/trademarks/keelson-78633786`; `https://tsdr.uspto.gov/statusview/sn78633786`; `https://tmsearch.uspto.gov/search/search-results?q=keelson` |
| EUIPO | inconclusive, see §4 | 2026-12-30 | queries below; `https://euipo.europa.eu/eSearch/#basic/1+1+1+1/100+100+100+100/keelson` |

USPTO web searches (2026-12-30): `"Keelson" trademark software company`.
EUIPO web searches (2026-12-30): `"Keelson" EUIPO trademark OR "EU trade mark"`. The search surfaced no EUIPO record. It did surface CIPO 544922 (`https://ised-isde.canada.ca/cipo/trademark-search/544922`) and a US building-materials mark 99794486 (`https://www.trademarkia.com/keelson-99794486`).

## 3. What the matrix says as a set of facts

This section lists the facts the gate can weigh. It carries no ordering and no recommendation.

- Free TLDs found: `conduro.dev`, `relvo.dev`, `pravon.dev`, `ducen.ai`. All five `.com` names and every other cell checked are registered.
- GitHub: every handle is taken (Conduro as an organization, the other four as users). The repository `2389-research/<name>` is free for all five.
- Go: `github.com/2389-research/<name>` has no versions for all five.
- Homebrew: no core formula, no core cask, and no 2389 tap formula for any of the five. The 2389 tap already carries `tracker.rb` and `dippin-lang.rb`.
- Trademark: no live US class 9/42 registration turned up for any candidate. Two applications in other classes are reported (PRAVON 50121976 class 16; KEELSON 75122396 insurance and 99794486 building materials) from third-party mirrors; their live status is unverified. The Relvo Canadian application covers classes 9 and 42.
- Every candidate name has some existing company or product use outside this project. See the risk line for each candidate.

## 4. Lookups that did not answer, and what was done instead

**USPTO.** The old TESS search is retired. The replacement at `https://tmsearch.uspto.gov/` is an Angular web app behind an AWS WAF challenge (`challenge.js` from `edge.sdk.awswaf.com`; the client fetches an AWS WAF token before it queries). Direct probes to guessed API paths (`https://tmsearch.uspto.gov/api/v1/trademark/search?q=conduro`, `https://tmsearch.uspto.gov/api/search?q=conduro`) returned 404 (S3 NoSuchKey), so there is no unauthenticated JSON endpoint to use. What was used instead, on 2026-12-30:
- `web_search` with the exact queries recorded in §2.
- `fetch_content` on the TSDR detail page for the one live hit (`https://tsdr.uspto.gov/statusview/sn50121976`) and on a third-party mirror of the Keelson class 42 record (`https://furm.com/trademarks/keelson-78633786`).
- A browser-openable URL for a human: `https://tmsearch.uspto.gov/search/search-results?q=<name>`.
The USPTO cells therefore mean "no record found by web search", not a clearance opinion.

**EUIPO.** `https://euipo.europa.eu/eSearch/` did not answer from this host on 2026-12-30. `curl -sL --max-time 20 -o /dev/null https://euipo.europa.eu/eSearch/` exited 56 (recv failure) and wrote no HTTP status. The TMview API at `https://www.tmdn.org/tmview/api/search/results` returned 200 with a WAF page that says "Request Rejected". The endpoints `https://euipo.europa.eu/copla/trademark/data/search?query=<name>` and `https://euipo.europa.eu/eSearch/api/basic/1/1/1/1/100/100/100/100/<name>` also failed to connect. What was used instead, on 2026-12-30: `web_search` with the EUIPO queries recorded in §2, and a browser-openable eSearch URL `https://euipo.europa.eu/eSearch/#basic/1+1+1+1/100+100+100+100/<name>`. Every EUIPO cell is therefore marked inconclusive, not clear.

**Note on `rdap.org`.** It returns 429 on bursts. All 429 answers were retried until the lookup returned 200 or 404, so every domain cell above records a real answer. A `404` from RDAP means the registry has no record for the domain today.

## 5. Reproduction

All cells are read-only lookups. For each `<name>` and each `<tld>` in `com dev ai`:

```bash
curl -sL -o /dev/null -w '%{http_code}\n' "https://rdap.org/domain/<name>.<tld>"   # 404 = likely available, 200 = registered
gh api -i "users/<name>" | head -1                                                # 200 = handle taken, 404 = free
gh api -i "orgs/<name>" | head -1                                                 # 200 = organization exists
gh api -i "repos/2389-research/<name>" | head -1                                  # 404 = repository free
curl -s "https://proxy.golang.org/github.com/2389-research/<name>/@v/list"        # 404 = no Go module versions
curl -s -o /dev/null -w '%{http_code}\n' "https://formulae.brew.sh/api/formula/<name>.json"
curl -s -o /dev/null -w '%{http_code}\n' "https://formulae.brew.sh/api/cask/<name>.json"
gh api repos/2389-research/homebrew-tap/contents/Formula    # tap formulas
```

To read a registered domain's registrar and expiry, print the RDAP body and read the registrar entity and the `expiration` event:

```bash
curl -sL "https://rdap.org/domain/<name>.<tld>"
```

## 6. What this memo leaves for the gate

Nothing in this file selects a candidate. The #586 decision is the operator's, against the gate criteria in `positioning-strategy.md` §3 and the facts above.
