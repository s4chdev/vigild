package dashboard

// page is the whole dashboard UI: no external assets, dark, large
// type so it stays readable in a demo video. It only renders events
// from /events; there are no controls, because there is nothing a
// viewer is allowed to do from here. Approval stays in the terminal.
const page = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>vigild dashboard</title>
<style>
  body { background:#0d1117; color:#e6edf3; font-family:ui-monospace,Menlo,Consolas,monospace;
         margin:0; padding:24px; font-size:17px; line-height:1.5; }
  h1 { font-size:28px; margin:0 0 4px; }
  .sub { color:#8b949e; margin-bottom:20px; }
  #status { display:inline-block; padding:6px 14px; border-radius:6px; font-weight:bold;
            background:#21262d; border:1px solid #30363d; margin-bottom:20px; }
  #status.down { background:#3d1d1d; border-color:#f85149; color:#ffa198; }
  #status.ok { background:#123524; border-color:#3fb950; color:#7ee787; }
  #status.working { background:#2d2a12; border-color:#d29922; color:#e3b341; }
  section { background:#161b22; border:1px solid #30363d; border-radius:8px;
            padding:16px 20px; margin-bottom:16px; }
  h2 { font-size:15px; text-transform:uppercase; letter-spacing:1px; color:#8b949e; margin:0 0 10px; }
  ul, ol { margin:0; padding-left:22px; }
  .empty { color:#8b949e; }
  .cmd { color:#79c0ff; }
  .skipped { color:#d29922; }
  .err { color:#f85149; }
  .done { color:#3fb950; }
  .time { color:#8b949e; font-size:14px; }
  #timeline li { margin-bottom:4px; }
</style>
</head>
<body>
<h1>vigild</h1>
<div class="sub">self-healing VPS agent, read-only dashboard. Approval happens in the terminal.</div>
<div id="status">waiting for events</div>

<section><h2>Diagnosis</h2><div id="diagnosis" class="empty">no incident yet</div>
<ol id="hypotheses"></ol></section>

<section><h2>Nexus rounds</h2><ul id="rounds"><li class="empty">none yet</li></ul>
<div id="nexus-total"></div></section>

<section><h2>Plan and results</h2><ul id="plan"><li class="empty">no plan yet</li></ul></section>

<section><h2>Timeline</h2><ul id="timeline"></ul></section>

<script>
"use strict";
var statusEl = document.getElementById("status");
var totalMs = 0, totalCalls = 0;
function el(id) { return document.getElementById(id); }
function li(parent, text, cls) {
  var n = document.createElement("li");
  n.textContent = text;
  if (cls) n.className = cls;
  parent.appendChild(n);
  return n;
}
function setStatus(text, cls) { statusEl.textContent = text; statusEl.className = cls || ""; }
function timeline(ev, text) {
  var t = ev.at ? new Date(ev.at).toLocaleTimeString() : "";
  var n = li(el("timeline"), "");
  var span = document.createElement("span");
  span.className = "time"; span.textContent = t + "  ";
  n.appendChild(span);
  n.appendChild(document.createTextNode(text));
}
var src = new EventSource("/events");
src.onmessage = function (m) {
  var ev = JSON.parse(m.data);
  var label = ev.retry ? " (retry)" : "";
  switch (ev.type) {
    case "watching":
      setStatus("watching", "ok"); timeline(ev, ev.message || "watching"); break;
    case "failure_detected":
      setStatus("failure detected", "down");
      timeline(ev, "Failure detected: " + (ev.reason || "")); break;
    case "evidence_collected":
      setStatus("evidence collected, investigating", "working");
      timeline(ev, "Evidence collected"); break;
    case "investigation":
      setStatus("diagnosed, awaiting terminal approval" + label, "working");
      el("diagnosis").className = "";
      el("diagnosis").textContent = (ev.diagnosis || "") +
        (ev.confidence ? " (confidence: " + ev.confidence + ")" : "") + label;
      el("hypotheses").innerHTML = "";
      (ev.hypotheses || []).forEach(function (h) { li(el("hypotheses"), h); });
      if (totalCalls === 0) el("rounds").innerHTML = "";
      (ev.rounds || []).forEach(function (r) {
        totalCalls++; totalMs += r.latency_ms || 0;
        var text = "Round " + totalCalls + ": " + r.kind +
          (r.requested && r.requested.length ? " (" + r.requested.join(", ") + ")" : "") +
          ", served model " + (r.served_model || "unavailable") +
          ", latency " + (r.latency_ms || 0) + "ms";
        if (r.hypothesis) text += ", hypothesis: " + r.hypothesis;
        li(el("rounds"), text);
      });
      el("nexus-total").textContent = "Total Nexus time: " + totalMs + "ms across " + totalCalls + " call(s)";
      el("plan").innerHTML = "";
      (ev.commands || []).forEach(function (c) { li(el("plan"), c, "cmd"); });
      if (!ev.commands || !ev.commands.length) li(el("plan"), "empty plan", "err");
      timeline(ev, "Investigation finished" + label + ": " + (ev.diagnosis || ""));
      break;
    case "results":
      (ev.results || []).forEach(function (r) {
        var text = r.command, cls = "done";
        if (r.skipped) { text += " (skipped: " + r.skipped + ")"; cls = "skipped"; }
        if (r.error) { text += " (error: " + r.error + ")"; cls = "err"; }
        li(el("plan"), text, cls);
        timeline(ev, "Result" + label + ": " + text);
      });
      setStatus("plan processed, verifying recovery" + label, "working");
      break;
    case "recovery":
      if (ev.recovered) { setStatus("recovered", "ok"); timeline(ev, "Recovery verified"); }
      else { setStatus("recovery not verified", "down"); timeline(ev, "Recovery not verified"); }
      break;
    case "diagnosis_failed":
      setStatus("diagnosis failed", "down");
      timeline(ev, "Diagnosis failed: " + (ev.message || "")); break;
    case "report_saved":
      timeline(ev, "Report saved: " + (ev.report || "")); break;
    default:
      timeline(ev, ev.message || ev.type);
  }
};
src.onerror = function () { setStatus("dashboard stream disconnected", "down"); };
</script>
</body>
</html>
`
