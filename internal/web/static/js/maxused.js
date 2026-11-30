// An account's usage ceiling (max_used) as the Accounts tab's Max used box
// shows and reads it, and as a choice card notes it.

// maxText shows a stored max_used: 95 → "95%", null → "" (the box's
// placeholder then says none).
export function maxText(v) {
  return v === null || v === undefined ? "" : `${v}%`;
}

// maxArg is the account.set value for the box's text: "" clears (null);
// "95", "95%" or "95 %" is the number, not bounded (the server refuses one
// outside 0–100 with its reason); any other text is sent as typed, trimmed,
// for the server to refuse as not a number.
export function maxArg(text) {
  const raw = String(text).trim();
  if (raw === "") return null;
  let t = raw;
  if (t.endsWith("%")) t = t.slice(0, -1).trim();
  return /^-?\d+(\.\d+)?$/.test(t) ? Number(t) : raw;
}
