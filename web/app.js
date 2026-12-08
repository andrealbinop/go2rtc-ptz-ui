const state = {
  cameras: [],
  defaultSpeed: 0.5,
  speed: 0.5,
  focusedCamera: null,
  streamQuality: {}, // cameraName -> "main" | "sub"
  activeMove: false,
  nudgeTimer: null,
};

const videoAttributeObservers = new WeakMap();

const el = {
  cameraTabs: document.getElementById("camera-tabs"),
  focusView: document.getElementById("focus-view"),
  focusStreamToggle: document.getElementById("focus-stream-toggle"),
  focusVideoSlot: document.getElementById("focus-video-slot"),
  ptzPanel: document.getElementById("ptz-panel"),
  ptzStopBtn: document.getElementById("ptz-stop-btn"),
  ptzSpeed: document.getElementById("ptz-speed"),
  ptzSpeedVal: document.getElementById("ptz-speed-val"),
  presetsSection: document.getElementById("presets-section"),
  presetsList: document.getElementById("presets-list"),
};

function getActiveStreamName(cam) {
  const q = state.streamQuality[cam.name] || "main";
  if (q === "sub" && cam.sub_stream) {
    return cam.sub_stream;
  }
  return cam.name;
}

function applyVideoAttributes(slot) {
  videoAttributeObservers.get(slot)?.disconnect();
  const apply = () => {
    const video = slot.querySelector("video");
    if (!video) return;
    video.playsInline = true;
    video.setAttribute("playsinline", "");
    video.setAttribute("webkit-playsinline", "");
  };
  apply();
  const observer = new MutationObserver(() => apply());
  observer.observe(slot, { childList: true, subtree: true });
  videoAttributeObservers.set(slot, observer);
}

function createVideoStreamElement(streamName) {
  const vs = document.createElement("video-stream");
  // go2rtc's VideoRTC component consumes src as a JS property, not an HTML attribute.
  vs.src = `/api/ws?src=${encodeURIComponent(streamName)}`;
  vs.mode = "webrtc,mse,hls,mjpeg";
  vs.setAttribute("muted", "");
  return vs;
}

function renderCameraTabs() {
  el.cameraTabs.innerHTML = "";
  for (const cam of state.cameras) {
    const tab = document.createElement("button");
    const selected = state.focusedCamera && state.focusedCamera.name === cam.name;
    tab.type = "button";
    tab.className = "camera-tab";
    tab.dataset.cameraName = cam.name;
    tab.textContent = cam.name;
    tab.setAttribute("aria-current", selected ? "page" : "false");
    tab.addEventListener("click", () => selectCamera(cam.name));
    el.cameraTabs.appendChild(tab);
  }
}

function updateCameraTabs() {
  for (const tab of el.cameraTabs.querySelectorAll(".camera-tab")) {
    tab.setAttribute("aria-current", tab.dataset.cameraName === state.focusedCamera?.name ? "page" : "false");
  }
}

function selectCamera(camName) {
  const cam = state.cameras.find((camera) => camera.name === camName);
  if (!cam || (state.focusedCamera && state.focusedCamera.name === camName)) return;

  if (state.focusedCamera) {
    const previous = state.focusedCamera;
    if (previous.ptz_enabled && state.activeMove) {
      sendPTZStop(previous.name);
    }
  }
  state.focusedCamera = cam;
  state.activeMove = false;

  el.focusView.classList.remove("hidden");
  for (const control of el.ptzPanel.querySelectorAll(".ptz-action")) {
    control.disabled = !cam.ptz_enabled;
  }

  if (cam.sub_stream) {
    el.focusStreamToggle.classList.remove("hidden");
    el.focusStreamToggle.textContent = (state.streamQuality[cam.name] || "main") === "sub" ? "SD" : "HD";
  } else {
    el.focusStreamToggle.classList.add("hidden");
  }

  updateCameraTabs();
  renderFocusStream();
  if (cam.ptz_enabled) {
    loadPresets(cam.name);
  } else {
    el.presetsSection.classList.add("hidden");
  }
}

function renderFocusStream() {
  const cam = state.focusedCamera;
  if (!cam) return;

  el.focusVideoSlot.innerHTML = "";
  applyVideoAttributes(el.focusVideoSlot);
  el.focusVideoSlot.appendChild(createVideoStreamElement(getActiveStreamName(cam)));
}

async function sendPTZ(payload) {
  try {
    const res = await fetch("/api/ptz", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(payload),
    });
    if (!res.ok) {
      const data = await res.json().catch(() => ({}));
      console.error(data.error || `PTZ error (${res.status})`);
    }
  } catch (err) {
    console.error("PTZ request failed", err);
  }
}

function sendPTZMove(camName, panDir, tiltDir, zoomDir) {
  clearTimeout(state.nudgeTimer);
  state.activeMove = true;
  const spd = state.speed;
  sendPTZ({
    camera: camName,
    action: "move",
    pan: panDir * spd,
    tilt: tiltDir * spd,
    zoom: zoomDir * spd,
  });

  state.nudgeTimer = setTimeout(() => sendPTZStop(camName), 250);
}

function sendPTZStop(camName) {
  clearTimeout(state.nudgeTimer);
  state.activeMove = false;
  sendPTZ({ camera: camName, action: "stop" });
}

async function loadPresets(camName) {
  el.presetsSection.classList.add("hidden");
  el.presetsList.innerHTML = "";
  try {
    const res = await fetch(`/api/ptz/presets?camera=${encodeURIComponent(camName)}`);
    if (!res.ok) return;
    const data = await res.json();
    if (!state.focusedCamera || state.focusedCamera.name !== camName) return;
    const presets = data.presets || [];
    if (presets.length === 0) return;

    for (const p of presets) {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "btn btn-sm ptz-action";
      btn.textContent = p.name || p.token;
      btn.addEventListener("click", () => {
        sendPTZ({ camera: camName, action: "preset", preset: p.token });
      });
      el.presetsList.appendChild(btn);
    }
    el.presetsSection.classList.remove("hidden");
  } catch {
    // Presets are optional; ignore errors silently.
  }
}

function bindEvents() {
  el.focusStreamToggle.addEventListener("click", () => {
    const cam = state.focusedCamera;
    if (!cam) return;
    const next = (state.streamQuality[cam.name] || "main") === "main" ? "sub" : "main";
    state.streamQuality[cam.name] = next;
    el.focusStreamToggle.textContent = next === "sub" ? "SD" : "HD";
    renderFocusStream();
  });

  el.ptzSpeed.addEventListener("input", (e) => {
    state.speed = parseFloat(e.target.value);
    el.ptzSpeedVal.textContent = state.speed.toFixed(1);
  });

  el.ptzStopBtn.addEventListener("click", () => {
    if (state.focusedCamera) sendPTZStop(state.focusedCamera.name);
  });

  const moveBtns = document.querySelectorAll(".dpad-btn[data-pan]");
  for (const btn of moveBtns) {
    const pan = parseFloat(btn.dataset.pan || "0");
    const tilt = parseFloat(btn.dataset.tilt || "0");
    const zoom = parseFloat(btn.dataset.zoom || "0");

    btn.addEventListener("pointerdown", (e) => {
      if (!state.focusedCamera) return;
      e.preventDefault();
      if (btn.setPointerCapture) {
        try { btn.setPointerCapture(e.pointerId); } catch {}
      }
      btn.classList.add("active");
      sendPTZMove(state.focusedCamera.name, pan, tilt, zoom);
    });

    const handleRelease = () => {
      btn.classList.remove("active");
    };

    btn.addEventListener("pointerup", handleRelease);
    btn.addEventListener("pointercancel", handleRelease);
    btn.addEventListener("pointerleave", handleRelease);
  }

  const keyMap = {
    ArrowUp: [0, 1, 0],
    KeyW: [0, 1, 0],
    ArrowDown: [0, -1, 0],
    KeyS: [0, -1, 0],
    ArrowLeft: [-1, 0, 0],
    KeyA: [-1, 0, 0],
    ArrowRight: [1, 0, 0],
    KeyD: [1, 0, 0],
    Equal: [0, 0, 1],
    NumpadAdd: [0, 0, 1],
    Minus: [0, 0, -1],
    NumpadSubtract: [0, 0, -1],
  };

  window.addEventListener("keydown", (e) => {
    if (!state.focusedCamera || !state.focusedCamera.ptz_enabled) return;
    if (e.target && ["INPUT", "TEXTAREA", "BUTTON", "SELECT"].includes(e.target.tagName)) return;

    if (e.code === "Space") {
      e.preventDefault();
      sendPTZStop(state.focusedCamera.name);
      return;
    }

    const vec = keyMap[e.code];
    if (!vec || e.repeat) return;
    e.preventDefault();
    sendPTZMove(state.focusedCamera.name, vec[0], vec[1], vec[2]);
  });

}

async function init() {
  bindEvents();
  try {
    const res = await fetch("/api/cameras");
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const data = await res.json();
    state.cameras = data.cameras || [];
    state.defaultSpeed = data.default_speed || 0.5;
    state.speed = state.defaultSpeed;
    el.ptzSpeed.value = String(state.speed);
    el.ptzSpeedVal.textContent = state.speed.toFixed(1);
    renderCameraTabs();
    if (state.cameras.length > 0) {
      selectCamera(state.cameras[0].name);
    }
  } catch (err) {
    console.error("Failed to load cameras", err);
  }
}

init();
