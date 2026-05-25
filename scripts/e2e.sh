#!/usr/bin/env bash
# End to end smoke against a running insider-api instance.
# Walks every flow the case study brief asks for:
#   1. List teams
#   2. Create a Mini Premier League season
#   3. Fetch initial standings / matches / forecast
#   4. Play next week, verify state transitions
#   5. Play all remaining weeks, verify season completes
#   6. Edit a played match, verify standings + forecast update
#   7. Reset season, verify clean state
#   8. Navigate by week via the snapshot endpoint
#
# Usage:
#   ./scripts/e2e.sh                            # against local http://localhost:8080
#   URL=https://insider-... ./scripts/e2e.sh    # against any deployed instance
#
# Requires curl and python3 on PATH. Exits non zero on the first
# assertion failure.

set -euo pipefail

URL="${URL:-http://localhost:8080}"

pass=0
fail=0

assert() {
    local desc="$1"
    local cond="$2"
    if eval "$cond"; then
        echo "  PASS  $desc"
        pass=$((pass + 1))
    else
        echo "  FAIL  $desc"
        echo "        condition: $cond"
        fail=$((fail + 1))
    fi
}

heading() {
    echo
    echo "=== $1 ==="
}

# ---- 0. health ----
heading "0. health"
HEALTH=$(curl -sS -o /dev/null -w '%{http_code}' "$URL/health")
assert "/health returns 200" "[ \"$HEALTH\" = '200' ]"

# ---- 1. teams ----
heading "1. teams catalogue"
TEAMS=$(curl -sS "$URL/api/v1/teams")
echo "$TEAMS" > /tmp/e2e_teams.json
TCOUNT=$(python3 -c 'import json; print(len(json.load(open("/tmp/e2e_teams.json"))))')
assert "team catalogue has the four canonical teams" "[ \"$TCOUNT\" -ge 4 ]"
HAS_ARS=$(python3 -c 'import json; print("yes" if any(t["name"]=="Arsenal" for t in json.load(open("/tmp/e2e_teams.json"))) else "no")')
HAS_LIV=$(python3 -c 'import json; print("yes" if any(t["name"]=="Liverpool" for t in json.load(open("/tmp/e2e_teams.json"))) else "no")')
HAS_MCI=$(python3 -c 'import json; print("yes" if any(t["name"]=="Manchester City" for t in json.load(open("/tmp/e2e_teams.json"))) else "no")')
HAS_CHE=$(python3 -c 'import json; print("yes" if any(t["name"]=="Chelsea" for t in json.load(open("/tmp/e2e_teams.json"))) else "no")')
assert "Arsenal present"         "[ \"$HAS_ARS\" = 'yes' ]"
assert "Liverpool present"       "[ \"$HAS_LIV\" = 'yes' ]"
assert "Manchester City present" "[ \"$HAS_MCI\" = 'yes' ]"
assert "Chelsea present"         "[ \"$HAS_CHE\" = 'yes' ]"

# Pull IDs for the four demo teams (decoupled from auto-increment values).
IDS=$(python3 -c '
import json
names = ["Arsenal", "Manchester City", "Liverpool", "Chelsea"]
teams = {t["name"]: t["id"] for t in json.load(open("/tmp/e2e_teams.json"))}
print(",".join(str(teams[n]) for n in names))
')
echo "  demo team IDs: $IDS"

# ---- 2. resolve the server-seeded league ----
heading "2. server-seeded Mini Premier League"
SEASONS=$(curl -sS "$URL/api/v1/seasons")
echo "$SEASONS" > /tmp/e2e_seasons.json
SID=$(python3 -c '
import json, sys
seasons = json.load(open("/tmp/e2e_seasons.json"))
named = [s for s in seasons if s["name"] == "Mini Premier League"]
if not named:
    sys.exit("no Mini Premier League season on server")
print(named[0]["id"])
')
assert "Mini Premier League present"  "[ -n \"$SID\" ]"
echo "  using season id: $SID"
# Reset so each E2E run starts from a clean slate.
curl -sS -X POST "$URL/api/v1/seasons/$SID/reset" > /dev/null
SEASON_META=$(curl -sS "$URL/api/v1/seasons/$SID")
TW=$(echo "$SEASON_META" | python3 -c 'import json, sys; print(json.load(sys.stdin)["total_weeks"])')
NT=$(echo "$SEASON_META" | python3 -c 'import json, sys; print(json.load(sys.stdin)["num_teams"])')
assert "season has 4 teams"  "[ \"$NT\" = '4' ]"
assert "season has 6 weeks"  "[ \"$TW\" = '6' ]"

# ---- 3. initial standings / matches / forecast ----
heading "3. initial state (no matches played)"
TABLE=$(curl -sS "$URL/api/v1/seasons/$SID/table")
echo "$TABLE" > /tmp/e2e_table.json
TOTAL_PLAYED=$(python3 -c '
import json
rows = json.load(open("/tmp/e2e_table.json"))
print(sum(r["played"] for r in rows))
')
assert "no matches played in initial table" "[ \"$TOTAL_PLAYED\" = '0' ]"

ALL_MATCHES=$(curl -sS "$URL/api/v1/seasons/$SID/matches")
echo "$ALL_MATCHES" > /tmp/e2e_matches.json
MCOUNT=$(python3 -c 'import json; print(len(json.load(open("/tmp/e2e_matches.json"))))')
PLAYED_COUNT=$(python3 -c 'import json; print(sum(1 for m in json.load(open("/tmp/e2e_matches.json")) if m["played"]))')
assert "12 fixtures total for a 4-team season"   "[ \"$MCOUNT\" = '12' ]"
assert "no fixture played yet"                   "[ \"$PLAYED_COUNT\" = '0' ]"

FC=$(curl -sS "$URL/api/v1/seasons/$SID/forecast")
echo "$FC" > /tmp/e2e_fc.json
FC_SUM=$(python3 -c '
import json
fc = json.load(open("/tmp/e2e_fc.json"))
print(round(sum(e["probability"] for e in fc["entries"]), 6))
')
FC_COUNT=$(python3 -c 'import json; print(len(json.load(open("/tmp/e2e_fc.json"))["entries"]))')
assert "forecast has 4 entries"          "[ \"$FC_COUNT\" = '4' ]"
assert "forecast probabilities sum to 1" "[ \"$FC_SUM\" = '1.0' ]"

# ---- 4. play next week ----
heading "4. play next week (week 1)"
PW=$(curl -sS -X POST "$URL/api/v1/seasons/$SID/play-week")
echo "$PW" > /tmp/e2e_pw.json
WEEK_JUST_PLAYED=$(python3 -c 'import json; print(json.load(open("/tmp/e2e_pw.json"))["week"])')
PLAYED_IN_WEEK=$(python3 -c 'import json; print(len(json.load(open("/tmp/e2e_pw.json"))["matches"]))')
assert "week 1 was played"           "[ \"$WEEK_JUST_PLAYED\" = '1' ]"
assert "two matches played in week 1" "[ \"$PLAYED_IN_WEEK\" = '2' ]"

TABLE2=$(curl -sS "$URL/api/v1/seasons/$SID/table")
echo "$TABLE2" > /tmp/e2e_table2.json
TOTAL_PLAYED_2=$(python3 -c 'import json; print(sum(r["played"] for r in json.load(open("/tmp/e2e_table2.json"))))')
TOTAL_POINTS_2=$(python3 -c 'import json; print(sum(r["points"] for r in json.load(open("/tmp/e2e_table2.json"))))')
# 4 teams * 1 match each = 4 played, sum of points per match is 3 (win/loss) or 2 (draw), * 2 matches = 4..6
assert "after week 1: 4 team-match entries played" "[ \"$TOTAL_PLAYED_2\" = '4' ]"
assert "after week 1: total points in {4,5,6}"     "[ \"$TOTAL_POINTS_2\" -ge 4 ] && [ \"$TOTAL_POINTS_2\" -le 6 ]"

# ---- 5. play all remaining ----
heading "5. play all remaining weeks"
PA=$(curl -sS -X POST "$URL/api/v1/seasons/$SID/play-all")
echo "$PA" > /tmp/e2e_pa.json
TABLE3=$(curl -sS "$URL/api/v1/seasons/$SID/table")
echo "$TABLE3" > /tmp/e2e_table3.json
TOTAL_PLAYED_3=$(python3 -c 'import json; print(sum(r["played"] for r in json.load(open("/tmp/e2e_table3.json"))))')
assert "after play-all: every team has played 6 matches (24 team-match entries)" "[ \"$TOTAL_PLAYED_3\" = '24' ]"

# Check that further play-week returns 409 (season complete).
COMPLETE_STATUS=$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$URL/api/v1/seasons/$SID/play-week")
assert "play-week on complete season returns 409" "[ \"$COMPLETE_STATUS\" = '409' ]"

# Forecast has converged to one winner.
FC2=$(curl -sS "$URL/api/v1/seasons/$SID/forecast")
echo "$FC2" > /tmp/e2e_fc2.json
TOP_PROB=$(python3 -c 'import json; fc = json.load(open("/tmp/e2e_fc2.json")); print(fc["entries"][0]["probability"])')
assert "after play-all the winner has probability 1.0" "[ \"$TOP_PROB\" = '1' ]"

# ---- 6. edit a played match ----
heading "6. edit a played match, verify standings recompute"
# Pick the first played match.
EDIT_TARGET=$(python3 -c '
import json
ms = json.load(open("/tmp/e2e_matches.json"))
# the matches.json was from BEFORE play-all; refetch fresh
')
ALL_PLAYED=$(curl -sS "$URL/api/v1/seasons/$SID/matches")
echo "$ALL_PLAYED" > /tmp/e2e_played.json
EDIT_INFO=$(python3 -c '
import json
ms = json.load(open("/tmp/e2e_played.json"))
target = next(m for m in ms if m["played"])
print(target["id"], target["home_goals"], target["away_goals"], target["home_id"], target["away_id"])
')
read TARGET_ID OLD_HG OLD_AG HOME_ID AWAY_ID <<< "$EDIT_INFO"
# Pick a clearly different scoreline so we can observe the change.
NEW_HG=7; NEW_AG=0
EDIT_STATUS=$(curl -sS -o /dev/null -w '%{http_code}' \
    -X PUT -H 'Content-Type: application/json' \
    -d "{\"home_goals\":$NEW_HG,\"away_goals\":$NEW_AG}" \
    "$URL/api/v1/seasons/$SID/matches/$TARGET_ID")
assert "PUT match returns 204" "[ \"$EDIT_STATUS\" = '204' ]"

# Confirm the new score persisted.
GOT_MATCH=$(curl -sS "$URL/api/v1/seasons/$SID/matches" | python3 -c "
import json, sys
ms = json.load(sys.stdin)
m = next(m for m in ms if m['id']==$TARGET_ID)
print(m['home_goals'], m['away_goals'])
")
read GOT_HG GOT_AG <<< "$GOT_MATCH"
assert "edited home goals persisted" "[ \"$GOT_HG\" = \"$NEW_HG\" ]"
assert "edited away goals persisted" "[ \"$GOT_AG\" = \"$NEW_AG\" ]"

# Standings should reflect the new lopsided result.
TABLE4=$(curl -sS "$URL/api/v1/seasons/$SID/table")
echo "$TABLE4" > /tmp/e2e_table4.json
HOME_GF=$(python3 -c "
import json
rows = json.load(open('/tmp/e2e_table4.json'))
r = next(r for r in rows if r['team_id'] == $HOME_ID)
print(r['goals_for'])
")
assert "home team's goals_for reflects the edit (>=$NEW_HG)" "[ \"$HOME_GF\" -ge '$NEW_HG' ]"

# ---- 7. reset season ----
heading "7. reset season"
RESET_STATUS=$(curl -sS -o /dev/null -w '%{http_code}' -X POST "$URL/api/v1/seasons/$SID/reset")
assert "reset returns 204" "[ \"$RESET_STATUS\" = '204' ]"

TABLE5=$(curl -sS "$URL/api/v1/seasons/$SID/table")
TOTAL_PLAYED_5=$(echo "$TABLE5" | python3 -c 'import json, sys; print(sum(r["played"] for r in json.load(sys.stdin)))')
assert "after reset: no matches played" "[ \"$TOTAL_PLAYED_5\" = '0' ]"

# Reset should also clear snapshots.
SNAP_FOR_WEEK_1=$(curl -sS -o /dev/null -w '%{http_code}' "$URL/api/v1/seasons/$SID/forecast?week=1")
assert "after reset: stored forecast snapshot for week 1 is gone (404)" "[ \"$SNAP_FOR_WEEK_1\" = '404' ]"

# Fixtures must remain so the season can be replayed.
ALL_MATCHES_AFTER_RESET=$(curl -sS "$URL/api/v1/seasons/$SID/matches")
MCOUNT_AFTER=$(echo "$ALL_MATCHES_AFTER_RESET" | python3 -c 'import json, sys; print(len(json.load(sys.stdin)))')
assert "after reset: fixtures remain (12 still in DB)" "[ \"$MCOUNT_AFTER\" = '12' ]"

# ---- 8. navigation via snapshot ----
heading "8. snapshot endpoint per-week navigation"
# Replay so we have weekly data to navigate.
curl -sS -X POST "$URL/api/v1/seasons/$SID/play-all" > /dev/null

for w in 0 1 2 3 4 5 6; do
    SNAP=$(curl -sS "$URL/api/v1/seasons/$SID/snapshot?week=$w")
    SNAP_WEEK=$(echo "$SNAP" | python3 -c 'import json, sys; print(json.load(sys.stdin)["week"])')
    CURRENT=$(echo "$SNAP" | python3 -c 'import json, sys; print(json.load(sys.stdin)["season"]["current_week"])')
    assert "snapshot week=$w returns snap.week=$w" "[ \"$SNAP_WEEK\" = \"$w\" ]"
    assert "snapshot week=$w returns current_week=7 (complete)" "[ \"$CURRENT\" = '7' ]"
done

# ---- 9. validation envelope ----
heading "9. validation error envelope shape"
BAD_ID=$(curl -sS "$URL/api/v1/seasons/abc")
ERR_CODE=$(echo "$BAD_ID" | python3 -c 'import json, sys; print(json.load(sys.stdin).get("code", ""))')
ERR_FIELD=$(echo "$BAD_ID" | python3 -c 'import json, sys; print(json.load(sys.stdin).get("field", ""))')
assert "bad path id: code=invalid_input" "[ \"$ERR_CODE\" = 'invalid_input' ]"
assert "bad path id: field=id"           "[ \"$ERR_FIELD\" = 'id' ]"

# Pick any played match id for the bad-body PUT test.
EDIT_TARGET_ID=$(curl -sS "$URL/api/v1/seasons/$SID/matches" | python3 -c 'import json, sys; ms=json.load(sys.stdin); print(next(m["id"] for m in ms if m["played"]))')
BAD_BODY=$(curl -sS -X PUT -H 'Content-Type: application/json' -d '{not json' "$URL/api/v1/seasons/$SID/matches/$EDIT_TARGET_ID")
ERR_CODE_2=$(echo "$BAD_BODY" | python3 -c 'import json, sys; print(json.load(sys.stdin).get("code", ""))')
assert "bad JSON body: code=invalid_input" "[ \"$ERR_CODE_2\" = 'invalid_input' ]"

NOT_FOUND=$(curl -sS -o /dev/null -w '%{http_code}' "$URL/api/v1/seasons/9999999")
assert "missing season: 404" "[ \"$NOT_FOUND\" = '404' ]"

# ---- summary ----
heading "summary"
echo "  passed: $pass"
echo "  failed: $fail"
if [ $fail -gt 0 ]; then
    exit 1
fi
echo
echo "  E2E green against $URL"
