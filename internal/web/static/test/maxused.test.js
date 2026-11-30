// Cases for js/maxused.js: how the Max used box shows an account's ceiling
// and what it sends for what was typed. subjects.test.js explains the
// harness.
import { maxText, maxArg } from "../js/maxused.js";

const cases = [
  ["no ceiling shows empty", () => maxText(null), ""],
  ["a missing ceiling shows empty", () => maxText(undefined), ""],
  ["a ceiling shows with %", () => maxText(95), "95%"],
  ["a fraction shows as stored", () => maxText(92.5), "92.5%"],
  ["0 is a ceiling, not none", () => maxText(0), "0%"],
  ["empty clears", () => maxArg(""), null],
  ["blank clears", () => maxArg("   "), null],
  ["a number", () => maxArg("95"), 95],
  ["a number with %", () => maxArg("95%"), 95],
  ["a number, space, %", () => maxArg(" 95 % "), 95],
  ["a fraction", () => maxArg("92.5"), 92.5],
  ["0 is a number, not a clear", () => maxArg("0"), 0],
  ["over 100 is sent unbounded", () => maxArg("120"), 120],
  ["below 0 is sent unbounded", () => maxArg("-1"), -1],
  ["text is sent as typed, trimmed", () => maxArg(" abc "), "abc"],
  ["a lone % is text", () => maxArg("%"), "%"],
  ["1e2 is text, not 100", () => maxArg("1e2"), "1e2"],
];

function check([name, fn, want]) {
  let got;
  try {
    got = fn();
  } catch (e) {
    got = "threw " + e.message;
  }
  return got === want ? null : `${name}: got ${JSON.stringify(got)}, want ${JSON.stringify(want)}`;
}

// run returns "PASS n" or "FAIL <case>; <case>…".
export function run() {
  const failed = cases.map(check).filter(Boolean);
  return failed.length ? "FAIL " + failed.join("; ") : `PASS ${cases.length}`;
}

if (typeof document !== "undefined") {
  document.getElementById("result").textContent = run();
}
