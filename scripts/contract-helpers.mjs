export const executableName = (name, platform = process.platform) => platform === 'win32' ? `${name}.exe` : name;

export function spawnFailure(label, result) {
  return `${label} failed: ${result.error?.message ?? (result.stderr?.trim() || `exit status ${result.status}`)}`;
}

/** A "needed by" date 30 days from now: the server refuses one before today. */
export const neededByDate = () => new Date(Date.now() + 30 * 864e5).toISOString().slice(0, 10);

/** The date the server posts entries on (fiscal.PacificDate). sv-SE writes YYYY-MM-DD. */
export const pacificDate = (at = Date.now()) => new Date(at).toLocaleDateString('sv-SE', { timeZone: 'America/Los_Angeles' });

/** Fiscal years (July to June) to create so entries can post now and an hour from now, in case the run passes midnight. */
export function missingFiscalYears(periods) {
  const dates = [pacificDate(), pacificDate(Date.now() + 36e5)];
  const missing = dates.filter((date) => !periods.some((p) => p.startDate <= date && date <= p.endDate && p.status === 'open'));
  return [...new Set(missing.map((date) => Number(date.slice(0, 4)) + (date.slice(5, 7) >= '07' ? 1 : 0)))];
}

/** The last fiscal year the API takes (2000 to 2100) that has no periods yet. */
export function unusedFiscalYear(periods) {
  let year = 2100;
  while (periods.some((p) => p.fiscalYear === year)) year--;
  return year;
}

/** Keys present on the wire that schema parsing removed, including inside arrays. */
export function droppedKeys(raw, parsed, path = '$') {
  if (!raw || typeof raw !== 'object') return [];
  return Object.keys(raw).flatMap((key) => {
    const next = Array.isArray(raw) ? `${path}[${key}]` : `${path}.${key}`;
    return parsed && Object.hasOwn(parsed, key) ? droppedKeys(raw[key], parsed[key], next) : [next];
  });
}

/** A step needed the body of a reply that had another status than the script expects. */
export class UnexpectedReply extends Error {}

/**
 * What a call hands back to the script. After an unexpected status the body is an error, or a
 * success nobody asked for: reading it as the planned reply stops the run and says so. Steps
 * that never read it go on.
 */
export function scriptReply(label, expect, { json, ...reply }) {
  if (reply.status === expect) return { ...reply, json };
  return Object.defineProperty(reply, 'json', {
    get() { throw new UnexpectedReply(`the next step needs the reply to ${label}, which answered ${reply.status}`); },
  });
}

/**
 * Runs the scripted calls and reports whether they all ran. A step that cannot go on is one more
 * problem, so the problems found before it, such as a refusal and its error body, are still printed.
 */
export async function runSteps(problems, signal, steps) {
  try {
    await steps();
    return true;
  } catch (error) {
    signal.throwIfAborted();
    problems.push(`stopped early: ${error instanceof UnexpectedReply ? error.message : error.stack}`);
    return false;
  }
}

/**
 * What a run proved about each endpoint: `succeeded` answered a call that was meant to work, with a
 * valid body; `refused` gave an error the script asked for. An error says nothing about the shape of
 * a success, so every endpoint needs a success unless it is listed with a reason: `errorOnly` (still
 * called, for its error) or `notCalled`.
 */
export function endpointCoverage(endpoints, { succeeded, refused }, { errorOnly, notCalled }) {
  const names = Object.keys(endpoints);
  const listed = [...Object.keys(errorOnly), ...Object.keys(notCalled)];
  const problems = [];
  const report = (message, found) => {
    if (found.length) problems.push(`${message}: ${found.map((name) => (endpoints[name] ? `${name} (${endpoints[name].method} ${endpoints[name].path})` : name)).join(', ')}`);
  };
  report('endpoints with no successful call', names.filter((name) => !succeeded.has(name) && !listed.includes(name)));
  report('endpoints listed as error-only that gave no expected error', Object.keys(errorOnly).filter((name) => endpoints[name] && !succeeded.has(name) && !refused.has(name)));
  report('endpoints on an exception list that do succeed, so take them off it', listed.filter((name) => succeeded.has(name)));
  report('exceptions without a reason', [...Object.entries(errorOnly), ...Object.entries(notCalled)].filter(([, reason]) => typeof reason !== 'string' || !reason.trim()).map(([name]) => name));
  report('exceptions that name no endpoint', listed.filter((name) => !endpoints[name]));
  const onlyRefused = names.filter((name) => refused.has(name) && !succeeded.has(name)).length;
  return { problems, succeeded: succeeded.size, errorOnly: onlyRefused, notCalled: names.length - succeeded.size - onlyRefused };
}
