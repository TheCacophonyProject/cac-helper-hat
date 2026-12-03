// Front end for the programmer. Plain JS with no dependencies, because the Pi
// is usually off the internet when it is being used.

const $ = (id) => document.getElementById(id);

const versionFields = {
  "battery-pcb": ["battery", "pcb"],
  "trap-pcb": ["trap", "pcb"],
  "camera-main": ["camera", "mainPCB"],
  "camera-power": ["camera", "powerPCB"],
  "camera-touch": ["camera", "touchPCB"],
  "camera-mic": ["camera", "micPCB"],
};

let jobRunning = false;

// Tabs

document.querySelectorAll(".tab").forEach((tab) => {
  tab.addEventListener("click", () => {
    document.querySelectorAll(".tab").forEach((t) => {
      const on = t === tab;
      t.setAttribute("aria-selected", String(on));
      $("tab-" + t.dataset.tab).hidden = !on;
    });
  });
});

// Reading and writing the form

function fillForm(state) {
  for (const [id, [section, key]] of Object.entries(versionFields)) {
    $(id).value = state[section][key];
  }
  $("battery-id").value = state.battery.id || "";
  $("trap-id").value = state.trap.id || "";
  $("camera-audio-only").checked = state.camera.audioOnly;
}

function readForm() {
  const version = (id) => {
    const el = $(id);
    const value = el.value.trim() || "v0.0.0";
    return value.startsWith("v") ? value : "v" + value;
  };
  return {
    camera: {
      mainPCB: version("camera-main"),
      powerPCB: version("camera-power"),
      touchPCB: version("camera-touch"),
      micPCB: version("camera-mic"),
      audioOnly: $("camera-audio-only").checked,
    },
    battery: { pcb: version("battery-pcb"), id: Number($("battery-id").value) || 0 },
    trap: { pcb: version("trap-pcb"), id: Number($("trap-id").value) || 0 },
  };
}

// A version is three numbers of 0 to 255, the same as what fits in the EEPROM.
function validVersion(value) {
  const parts = value.replace(/^v/, "").split(".");
  return (
    parts.length === 3 &&
    parts.every((p) => /^\d{1,3}$/.test(p) && Number(p) <= 255)
  );
}

function markInvalidVersions() {
  let ok = true;
  for (const id of Object.keys(versionFields)) {
    const el = $(id);
    const bad = el.value.trim() !== "" && !validVersion(el.value.trim());
    el.classList.toggle("invalid", bad);
    if (bad) ok = false;
  }
  return ok;
}

document.querySelectorAll('input[type="text"]').forEach((el) => {
  el.addEventListener("input", markInvalidVersions);
});

// Save the values as soon as they're changed, so they're kept for the HAT
// button and the next visit, not just when a job is started.
async function saveForm() {
  if (!markInvalidVersions()) return;
  try {
    const res = await fetch("/api/state", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(readForm()),
    });
    if (!res.ok) {
      const body = await res.json().catch(() => ({}));
      showLocalError(body.error || "Could not save the values");
    }
  } catch (err) {
    setBoardState(null);
  }
}

Object.keys(versionFields)
  .concat(["battery-id", "trap-id", "camera-audio-only"])
  .forEach((id) => $(id).addEventListener("change", saveForm));

// Status

// refreshStatus updates what the Pi reports. The form is only filled in when
// asked (on load, and after a job when the device ID may have stepped up), so
// the regular refresh doesn't wipe out what is being typed.
async function refreshStatus(fill = false) {
  try {
    const res = await fetch("/api/status");
    const status = await res.json();
    if (fill) fillForm(status.state);
    $("version").textContent = status.version;
    $("host").textContent = status.ip ? "http://" + status.ip : "";
    const firmware = status.firmware || {};
    setText("battery-firmware", firmware["solar-battery-firmware"]);
    setText("battery-firmware-2", firmware["solar-battery-firmware"]);
    $("rp2040-firmware").textContent = firmware["rp2040"] || "none uploaded";
    setBoardState(status.eepromPresent);
  } catch (err) {
    setBoardState(null);
  }
}

function setText(id, value) {
  $(id).textContent = value || "none downloaded";
}

function setBoardState(present) {
  const el = $("board-state");
  if (present === null) {
    el.textContent = "programmer offline";
    el.className = "pill missing";
    return;
  }
  el.textContent = present ? "board connected" : "no board detected";
  el.className = "pill " + (present ? "connected" : "missing");
}

// Jobs

async function startJob(name) {
  if (!markInvalidVersions()) {
    showLocalError("Check the PCB versions, each part has to be 0 to 255.");
    return;
  }
  const res = await fetch("/api/jobs/" + name, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(readForm()),
  });
  if (!res.ok) {
    const body = await res.json().catch(() => ({}));
    showLocalError(body.error || "Could not start the job");
  }
}

function showLocalError(message) {
  const panel = $("job");
  panel.className = "failed";
  $("job-name").textContent = "Not started";
  $("job-status").textContent = message;
  $("job-log").textContent = "";
  $("job-cancel").hidden = true;
  $("job-close").hidden = false;
}

function renderJob(job) {
  const panel = $("job");
  const log = $("job-log");

  if (!job.id) {
    panel.className = "idle";
    $("job-name").textContent = "Nothing running";
    $("job-status").textContent = "";
    $("job-cancel").hidden = true;
    $("job-close").hidden = true;
    return;
  }

  $("job-name").textContent = job.name;
  const stuck = log.scrollTop + log.clientHeight >= log.scrollHeight - 20;
  log.textContent = (job.lines || []).join("\n");
  if (stuck) log.scrollTop = log.scrollHeight;

  if (job.running) {
    panel.className = "running";
    $("job-status").textContent = "running";
    $("job-cancel").hidden = false;
    $("job-close").hidden = true;
  } else if (job.error) {
    panel.className = "failed";
    $("job-status").textContent = job.error;
    $("job-cancel").hidden = true;
    $("job-close").hidden = false;
  } else {
    panel.className = "ok";
    $("job-status").textContent = "done";
    $("job-cancel").hidden = true;
    $("job-close").hidden = false;
  }

  const pct = job.progress >= 0 ? job.progress * 100 : 100;
  $("job-fill").style.width = pct + "%";

  // The device ID steps up after a successful program, so pull the new values
  // in once the job stops.
  if (jobRunning && !job.running) refreshStatus(true);
  jobRunning = job.running;

  setButtonsEnabled(!job.running);
}

function setButtonsEnabled(enabled) {
  document.querySelectorAll("[data-job], [data-read], [data-power]").forEach((b) => {
    b.disabled = !enabled;
  });
}

function watchJobs() {
  const events = new EventSource("/api/events");
  events.onmessage = (e) => renderJob(JSON.parse(e.data));
  events.onerror = () => {
    // EventSource retries on its own, just show that we lost the Pi.
    setBoardState(null);
  };
}

// Buttons

document.querySelectorAll("[data-job]").forEach((b) => {
  b.addEventListener("click", () => startJob(b.dataset.job));
});

document.querySelectorAll("[data-read]").forEach((b) => {
  b.addEventListener("click", async () => {
    const res = await fetch("/api/eeprom?device=" + b.dataset.read);
    const body = await res.json();
    const panel = $("job");
    panel.className = body.error ? "failed" : "ok";
    $("job-name").textContent = "Read EEPROM";
    $("job-status").textContent = body.error || "read";
    $("job-log").textContent = body.summary || "";
    $("job-cancel").hidden = true;
    $("job-close").hidden = false;
    refreshStatus();
  });
});

document.querySelectorAll("[data-power]").forEach((b) => {
  b.addEventListener("click", async () => {
    const action = b.dataset.power;
    if (!confirm(action === "reboot" ? "Reboot the Pi?" : "Shut the Pi down?")) return;
    await fetch("/api/power/" + action, { method: "POST" });
    setBoardState(null);
  });
});

$("job-cancel").addEventListener("click", () => {
  fetch("/api/jobs/cancel", { method: "POST" });
});

$("job-close").addEventListener("click", () => {
  $("job").className = "idle";
  $("job-name").textContent = "Nothing running";
  $("job-status").textContent = "";
  $("job-close").hidden = true;
});

// Battery serial output

let serialEvents = null;

const serialFields = [
  ["Battery ID", (s) => s.batteryID],
  ["Firmware", (s) => s.firmware],
  ["Up", (s) => formatSeconds(s.seconds)],
  ["Pack", (s) => `${s.vbatmV} mV, ${s.ibatmA} mA (coulomb counter ${s.ibatCCmA} mA)`],
  ["Cells", (s) => `${s.cell1mV} / ${s.cell2mV} / ${s.cell3mV} mV`],
  ["Input", (s) => `${s.vbusmV} mV, ${s.ibusmA} mA, ${s.vbusStatus}${s.powerGood ? ", power good" : ""}`],
  ["Charging", (s) => s.chargingStatus],
  ["Temperature", (s) =>
    `AHT20 ${(s.tempAHTdC / 10).toFixed(1)}°C, BQ76920 ${(s.tempBQ76920dC / 10).toFixed(1)}°C, ` +
    `BQ25798 ${(s.tempBQ25798dC / 10).toFixed(1)}°C`],
  ["Humidity", (s) => s.humidityPct + "%"],
  ["Heater", (s) => (s.heaterOn ? "on" : "off")],
  ["Faults", (s) => (s.faults && s.faults.length ? s.faults.join(" ") : "none")],
];

function formatSeconds(total) {
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  return `${h}h ${m}m ${total % 60}s`;
}

function renderSerialStatus(status, time) {
  const dl = $("serial-status");
  dl.replaceChildren();
  for (const [label, value] of serialFields) {
    const dt = document.createElement("dt");
    dt.textContent = label;
    const dd = document.createElement("dd");
    dd.textContent = value(status);
    dl.append(dt, dd);
  }
  dl.hidden = false;
  $("serial-state").textContent = "last status " + new Date(time).toLocaleTimeString();
}

function appendSerialRaw(hex, time) {
  const pre = $("serial-raw");
  const bytes = hex.match(/../g).join(" ");
  const lines = (pre.textContent ? pre.textContent.split("\n") : []).slice(-199);
  lines.push(new Date(time).toLocaleTimeString() + "  " + bytes);
  pre.textContent = lines.join("\n");
  pre.scrollTop = pre.scrollHeight;
}

function startSerial() {
  serialEvents = new EventSource("/api/serial");
  $("serial-toggle").textContent = "Stop reading";
  $("serial-state").textContent = "waiting for the battery...";
  serialEvents.onmessage = (e) => {
    const msg = JSON.parse(e.data);
    if (msg.error) {
      $("serial-state").textContent = msg.error;
      stopSerial(false);
    } else if (msg.status) {
      renderSerialStatus(msg.status, msg.time);
    } else if (msg.raw) {
      appendSerialRaw(msg.raw, msg.time);
    }
  };
}

function stopSerial(clearState = true) {
  if (serialEvents) serialEvents.close();
  serialEvents = null;
  $("serial-toggle").textContent = "Start reading";
  if (clearState) $("serial-state").textContent = "";
}

$("serial-toggle").addEventListener("click", () => {
  if (serialEvents) stopSerial();
  else startSerial();
});

// RP2040

$("rp2040-upload").addEventListener("change", async (e) => {
  const file = e.target.files[0];
  e.target.value = "";
  if (!file) return;
  $("rp2040-firmware").textContent = "uploading " + file.name + "...";
  const res = await fetch("/api/rp2040/firmware?name=" + encodeURIComponent(file.name), {
    method: "POST",
    body: file,
  });
  const body = await res.json().catch(() => ({}));
  if (!res.ok) showLocalError(body.error || "Upload failed");
  refreshStatus();
});

let rp2040Events = null;

function appendLog(pre, text) {
  const stuck = pre.scrollTop + pre.clientHeight >= pre.scrollHeight - 20;
  const lines = (pre.textContent ? pre.textContent.split("\n") : []).slice(-999);
  lines.push(text);
  pre.textContent = lines.join("\n");
  if (stuck) pre.scrollTop = pre.scrollHeight;
}

function startRP2040Logs() {
  rp2040Events = new EventSource("/api/rp2040/logs");
  $("rp2040-logs-toggle").textContent = "Stop reading";
  $("rp2040-logs-state").textContent = "connecting over SWD...";
  rp2040Events.onmessage = (e) => {
    const msg = JSON.parse(e.data);
    const time = new Date(msg.time).toLocaleTimeString();
    if (msg.error) {
      $("rp2040-logs-state").textContent = msg.error;
    } else {
      $("rp2040-logs-state").textContent = "reading";
      appendLog($("rp2040-logs"), time + "  " + msg.line);
    }
  };
}

function stopRP2040Logs() {
  if (rp2040Events) rp2040Events.close();
  rp2040Events = null;
  $("rp2040-logs-toggle").textContent = "Start reading";
  $("rp2040-logs-state").textContent = "";
}

$("rp2040-logs-toggle").addEventListener("click", () => {
  if (rp2040Events) stopRP2040Logs();
  else startRP2040Logs();
});

$("rp2040-logs-clear").addEventListener("click", () => {
  $("rp2040-logs").textContent = "";
});

refreshStatus(true);
watchJobs();
// Pick up a board being plugged in or unplugged without a refresh.
setInterval(refreshStatus, 5000);
