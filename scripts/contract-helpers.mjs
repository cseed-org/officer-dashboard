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

/** The endpoints that answered no success and have no reason listed. An expected error proves nothing about a success. */
export function unproven(names, succeeded, refused, { errorOnly, notCalled }) {
  return names.filter((name) => !succeeded.has(name) && !(refused.has(name) ? errorOnly : notCalled)[name]?.trim());
}
