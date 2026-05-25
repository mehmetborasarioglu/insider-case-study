// Mini Premier League UI. Vanilla JS over fetch.
// One /snapshot fetch per visible week. Snapshots cached per week so
// prev/next navigation is instant.

const API = '/api/v1';
// The single league this UI is built around. The server seeds it at
// startup so the UI just resolves it by name.
const LEAGUE_NAME = 'Mini Premier League';

const state = {
  seasonId: Number(localStorage.getItem('insider.seasonId')) || null,
  viewWeek: 0,            // 0 = pre-season; N = state after week N played
  currentWeek: 1,         // server's next-to-play week
  totalWeeks: 6,
  teams: {},
  weekCache: new Map(),   // week -> snapshot
};

// ---------- helpers

async function fetchJSON(url, opts = {}) {
  const res = await fetch(url, opts);
  const txt = await res.text();
  let body;
  try { body = txt ? JSON.parse(txt) : null; } catch { body = txt; }
  if (!res.ok) {
    // Surface the structured error envelope when present:
    //   { "error": "<msg>", "code": "<token>", "field": "<input>" }
    // The field prefix helps reviewers see which input was rejected.
    let msg;
    if (body && body.error) {
      msg = body.field ? `${body.field}: ${body.error}` : body.error;
      if (body.code) msg += ` [${body.code}]`;
    } else {
      msg = `HTTP ${res.status}`;
    }
    throw new Error(msg);
  }
  return body;
}

function setStatus(msg, kind = 'info') {
  const el = document.getElementById('status');
  el.textContent = msg || '';
  el.className = '';
  if (msg) el.classList.add(kind === 'error' ? 'error' : 'busy');
}

let inFlight = 0;
function setButtonsDisabled(disabled) {
  ['btn-play-week', 'btn-play-all', 'btn-reset', 'btn-prev-week', 'btn-next-week']
    .forEach(id => { document.getElementById(id).disabled = disabled; });
}

async function busy(label, fn) {
  inFlight++;
  setStatus(label);
  setButtonsDisabled(true);
  try {
    return await fn();
  } catch (err) {
    setStatus(`${label} failed: ${err.message}`, 'error');
    throw err;
  } finally {
    inFlight--;
    if (inFlight === 0) {
      setStatus('');
      setButtonsDisabled(false);
      tuneNavButtons();
    }
  }
}

function tuneNavButtons() {
  // viewWeek N means "state after week N was played".
  // 0 is the pre-season starting state. Cap navigation at the latest
  // played week so the user never lands on a view with no data.
  const lastPlayed = Math.max(0, state.currentWeek - 1);
  document.getElementById('btn-prev-week').disabled = state.viewWeek <= 0;
  document.getElementById('btn-next-week').disabled = state.viewWeek >= lastPlayed;
  const complete = state.currentWeek > state.totalWeeks;
  document.getElementById('btn-play-week').disabled = complete;
  document.getElementById('btn-play-all').disabled = complete;
}

function invalidateCache() { state.weekCache.clear(); }

// ---------- league bootstrap

// Returns the ID of the canonical Mini Premier League. Server seeds
// it at startup, so it should always exist. Falls back to the most
// recent season if the name has been customised; surfaces a clear
// error if the DB has no seasons at all.
async function resolveLeagueId() {
  const seasons = await fetchJSON(`${API}/seasons`);
  const named = seasons.find(s => s.name === LEAGUE_NAME);
  if (named) return named.id;
  if (seasons.length > 0) return seasons[0].id;
  throw new Error(`no '${LEAGUE_NAME}' season on the server; run \`make seed\` and restart`);
}

async function refreshTeamsCache() {
  const teams = await fetchJSON(`${API}/teams`);
  state.teams = {};
  teams.forEach(t => { state.teams[t.id] = t; });
}

// ---------- bootstrap

async function bootstrap() {
  try {
    await refreshTeamsCache();

    state.seasonId = await resolveLeagueId();
    localStorage.setItem('insider.seasonId', String(state.seasonId));

    setStatus('Loading');
    setButtonsDisabled(true);
    const snap = await fetchJSON(`${API}/seasons/${state.seasonId}/snapshot`);
    syncFromSnapshot(snap);
    state.viewWeek = snap.week;
    state.weekCache.set(state.viewWeek, snap);
    render(snap);
    setStatus('');
    setButtonsDisabled(false);
    tuneNavButtons();
  } catch (err) {
    setStatus(`Failed to start: ${err.message}`, 'error');
  }
}

async function refresh() {
  const week = state.viewWeek;
  const cached = state.weekCache.get(week);

  if (cached) {
    render(cached);
    revalidate(week);
    return;
  }

  return busy('Loading', async () => {
    const snap = await fetchJSON(`${API}/seasons/${state.seasonId}/snapshot?week=${week}`);
    syncFromSnapshot(snap);
    state.weekCache.set(week, snap);
    // Guard against stale completion: if the user navigated away while
    // this fetch was in flight, do not let it overwrite the newer view.
    if (state.viewWeek === week) render(snap);
  });
}

async function revalidate(week) {
  try {
    const snap = await fetchJSON(`${API}/seasons/${state.seasonId}/snapshot?week=${week}`);
    syncFromSnapshot(snap);
    state.weekCache.set(week, snap);
    if (state.viewWeek === week) render(snap);
  } catch (_) { /* cached view is still acceptable */ }
}

function syncFromSnapshot(snap) {
  state.totalWeeks = snap.season.total_weeks;
  state.currentWeek = snap.season.current_week;
  const lastPlayed = Math.max(0, state.currentWeek - 1);
  if (state.viewWeek > lastPlayed) state.viewWeek = lastPlayed;
  if (state.viewWeek < 0) state.viewWeek = 0;
}

function render(snap) {
  document.getElementById('subtitle').textContent =
    `${snap.season.num_teams} teams · ${snap.season.total_weeks} weeks`;
  document.getElementById('week-label').textContent = `Week ${state.viewWeek}`;
  document.getElementById('matches-week-label').textContent = `— Week ${state.viewWeek}`;
  document.getElementById('forecast-week-label').textContent = `— Week ${state.viewWeek}`;

  renderTable(snap.table);
  renderMatches(snap.matches, snap);
  renderForecast(snap.forecast);
  tuneNavButtons();
}

function renderTable(rows) {
  const tbody = document.querySelector('#tbl-standings tbody');
  tbody.innerHTML = '';
  rows.forEach((r, i) => {
    const tr = document.createElement('tr');
    tr.innerHTML = `
      <td>${i + 1}</td>
      <td>${escapeHtml(r.team_name)}</td>
      <td>${r.played}</td>
      <td>${r.wins}</td>
      <td>${r.draws}</td>
      <td>${r.losses}</td>
      <td>${r.goals_for}</td>
      <td>${r.goals_against}</td>
      <td>${r.goal_diff > 0 ? '+' : ''}${r.goal_diff}</td>
      <td><strong>${r.points}</strong></td>`;
    tbody.appendChild(tr);
  });
}

function renderMatches(matches, snap) {
  const list = document.getElementById('matches-list');
  list.innerHTML = '';
  if (!matches || matches.length === 0) {
    const msg = state.viewWeek === 0
      ? 'Pre season. Click Play Next Week to begin.'
      : 'No matches in this week.';
    list.innerHTML = `<p class="empty-note">${msg}</p>`;
    return;
  }
  matches.forEach(m => {
    const row = document.createElement('div');
    row.className = m.played ? 'match-row played' : 'match-row unplayed';
    const home = state.teams[m.home_id]?.name ?? `#${m.home_id}`;
    const away = state.teams[m.away_id]?.name ?? `#${m.away_id}`;
    if (m.played) {
      row.innerHTML = `
        <span class="team team-home">${escapeHtml(home)}</span>
        <input class="score" type="number" min="0" data-field="home" value="${m.home_goals}">
        <span class="sep">—</span>
        <input class="score" type="number" min="0" data-field="away" value="${m.away_goals}">
        <span class="team team-away">${escapeHtml(away)}</span>
        <button class="save-btn" data-match="${m.id}" data-home="${m.home_goals}" data-away="${m.away_goals}">Save</button>`;
    } else {
      row.innerHTML = `
        <span class="team team-home">${escapeHtml(home)}</span>
        <span class="score-cell"><em>— vs —</em></span>
        <span class="team team-away">${escapeHtml(away)}</span>`;
    }
    list.appendChild(row);
  });

  list.querySelectorAll('button.save-btn').forEach(btn => {
    btn.addEventListener('click', async () => {
      const matchId = Number(btn.dataset.match);
      const oldHome = Number(btn.dataset.home);
      const oldAway = Number(btn.dataset.away);
      const row = btn.closest('.match-row');
      const newHome = Number(row.querySelector('input[data-field=home]').value);
      const newAway = Number(row.querySelector('input[data-field=away]').value);
      if (newHome === oldHome && newAway === oldAway) return;

      // Wrap in busy() so Prev/Next/Play/Reset are disabled while the
      // edit is in flight; otherwise the user can navigate mid-save and
      // see an inconsistent view.
      try {
        await busy('Saving', async () => {
          applyOptimisticEdit(snap, matchId, newHome, newAway);
          render(snap);
          await fetchJSON(`${API}/seasons/${state.seasonId}/matches/${matchId}`, {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ home_goals: newHome, away_goals: newAway }),
          });
          invalidateCache();
          await refresh();
        });
      } catch (err) {
        applyOptimisticEdit(snap, matchId, oldHome, oldAway);
        render(snap);
        // busy() already surfaced the error; nothing more to do.
      }
    });
  });
}

function applyOptimisticEdit(snap, matchId, homeGoals, awayGoals) {
  const m = snap.matches.find(x => x.id === matchId);
  if (!m) return;
  const dHome = homeGoals - m.home_goals;
  const dAway = awayGoals - m.away_goals;
  const oldRes = signOf(m.home_goals - m.away_goals);
  const newRes = signOf(homeGoals - awayGoals);
  m.home_goals = homeGoals;
  m.away_goals = awayGoals;

  const homeRow = snap.table.find(r => r.team_id === m.home_id);
  const awayRow = snap.table.find(r => r.team_id === m.away_id);
  if (!homeRow || !awayRow) return;
  homeRow.goals_for     += dHome;  homeRow.goals_against += dAway;
  awayRow.goals_for     += dAway;  awayRow.goals_against += dHome;
  homeRow.goal_diff = homeRow.goals_for - homeRow.goals_against;
  awayRow.goal_diff = awayRow.goals_for - awayRow.goals_against;

  if (oldRes !== newRes) {
    applyResult(homeRow, awayRow, oldRes, -1);
    applyResult(homeRow, awayRow, newRes, +1);
  }
}

function signOf(n) { return n > 0 ? 1 : n < 0 ? -1 : 0; }

function applyResult(homeRow, awayRow, sign, delta) {
  if (sign === 0) {
    homeRow.draws += delta;  awayRow.draws += delta;
    homeRow.points += delta; awayRow.points += delta;
  } else if (sign > 0) {
    homeRow.wins   += delta; awayRow.losses += delta;
    homeRow.points += 3 * delta;
  } else {
    homeRow.losses += delta; awayRow.wins   += delta;
    awayRow.points += 3 * delta;
  }
}

function renderForecast(fc) {
  const container = document.getElementById('bars');
  container.innerHTML = '';
  if (!fc || !fc.entries || fc.entries.length === 0) {
    container.innerHTML = '<p class="empty-note">No forecast for this week.</p>';
    return;
  }
  fc.entries.forEach(e => {
    const pct = (e.probability * 100).toFixed(1);
    const div = document.createElement('div');
    div.className = 'bar';
    div.innerHTML = `
      <span class="bar-name">${escapeHtml(e.team_name || `#${e.team_id}`)}</span>
      <span class="bar-pct">${pct}%</span>
      <div class="bar-track"><div class="bar-fill"></div></div>`;
    // Width is set via the CSSOM so we don't need style-src 'unsafe-inline'.
    div.querySelector('.bar-fill').style.width = pct + '%';
    container.appendChild(div);
  });
}

function escapeHtml(s) {
  return String(s).replace(/[&<>"']/g, c => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  }[c]));
}

// ---------- event wiring

document.getElementById('btn-play-week').addEventListener('click', async () => {
  invalidateCache();
  await busy('Playing next week', () =>
    fetchJSON(`${API}/seasons/${state.seasonId}/play-week`, { method: 'POST' }),
  );
  // state.currentWeek is still the OLD next-to-play (= the week we just
  // played). The view should land on that week to show its results.
  state.viewWeek = Math.min(state.totalWeeks, state.currentWeek);
  await refresh();
});

document.getElementById('btn-play-all').addEventListener('click', async () => {
  invalidateCache();
  await busy('Playing all remaining weeks', () =>
    fetchJSON(`${API}/seasons/${state.seasonId}/play-all`, { method: 'POST' }),
  );
  state.viewWeek = state.totalWeeks;
  await refresh();
});

document.getElementById('btn-reset').addEventListener('click', async () => {
  if (!confirm('Reset this league? All results will be cleared.')) return;
  invalidateCache();
  await busy('Resetting', () =>
    fetchJSON(`${API}/seasons/${state.seasonId}/reset`, { method: 'POST' }),
  );
  state.viewWeek = 0;
  await refresh();
});

document.getElementById('btn-prev-week').addEventListener('click', async () => {
  if (state.viewWeek > 0) {
    state.viewWeek -= 1;
    await refresh();
  }
});

document.getElementById('btn-next-week').addEventListener('click', async () => {
  const lastPlayed = Math.max(0, state.currentWeek - 1);
  if (state.viewWeek < lastPlayed) {
    state.viewWeek += 1;
    await refresh();
  }
});

bootstrap();
