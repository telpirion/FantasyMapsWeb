const state = {
  maps: [],
  filteredMaps: [],
  showCardGrids: true,
  trainingOnly: false,
  activeMap: null,
  activeImage: null,
  activeCanvasScale: 1,
  lastParsedMap: null,
  manualTool: "draw-cell", // "draw-cell" | "drag-origin"
  dragState: null,
  config: {
    authMode: "off",
    readOnly: false,
    firebaseEnabled: false,
    firebase: null,
  },
  authUser: null,
  canWrite: true,
  idToken: "",
  firebaseAuth: null,
};

const els = {
  tabBrowse: document.getElementById("tab-browse"),
  tabParse: document.getElementById("tab-parse"),
  viewBrowse: document.getElementById("view-browse"),
  viewParse: document.getElementById("view-parse"),
  pillStorage: document.getElementById("pill-storage"),
  pillPredictor: document.getElementById("pill-predictor"),
  authControls: document.getElementById("auth-controls"),
  authUserPill: document.getElementById("auth-user-pill"),
  btnSignIn: document.getElementById("btn-sign-in"),
  btnSignOut: document.getElementById("btn-sign-out"),
  authGate: document.getElementById("auth-gate"),
  btnGateSignIn: document.getElementById("btn-gate-sign-in"),
  authGateError: document.getElementById("auth-gate-error"),
  mapCount: document.getElementById("map-count"),
  trainingCount: document.getElementById("training-count"),
  btnDownloadTrainingManifest: document.getElementById("btn-download-training-manifest"),
  mapsGrid: document.getElementById("maps-grid"),
  browseStatus: document.getElementById("browse-status"),
  searchMaps: document.getElementById("search-maps"),
  toggleCardGrids: document.getElementById("toggle-card-grids"),
  toggleTrainingOnly: document.getElementById("toggle-training-only"),
  btnRefresh: document.getElementById("btn-refresh"),

  // Parse form
  parseForm: document.getElementById("parse-form"),
  fileUpload: document.getElementById("file-upload"),
  dropzone: document.getElementById("dropzone"),
  dropzoneTitle: document.getElementById("dropzone-title"),
  dropzoneSubtitle: document.getElementById("dropzone-subtitle"),
  fileNameInput: document.getElementById("file-name"),
  saveToStorage: document.getElementById("save-to-storage"),
  btnParseSubmit: document.getElementById("btn-parse-submit"),
  parseProgress: document.getElementById("parse-progress"),
  parseBackendPill: document.getElementById("parse-backend-pill"),
  parseEmpty: document.getElementById("parse-empty"),
  parseResultContent: document.getElementById("parse-result-content"),
  parseCanvas: document.getElementById("parse-canvas"),
  parseVttSummary: document.getElementById("parse-vtt-summary"),
  btnParseDownloadJson: document.getElementById("btn-parse-download-json"),
  btnParseDownloadDd2vtt: document.getElementById("btn-parse-download-dd2vtt"),
  btnParseOpenInspector: document.getElementById("btn-parse-open-inspector"),

  // Inspector modal & manual labeling
  modal: document.getElementById("inspector-modal"),
  btnCloseModal: document.getElementById("btn-close-modal"),
  inspectorTitle: document.getElementById("inspector-title"),
  inspectorSubtitle: document.getElementById("inspector-subtitle"),
  inspectorCanvas: document.getElementById("inspector-canvas"),
  toolDrawCell: document.getElementById("tool-draw-cell"),
  toolDragOrigin: document.getElementById("tool-drag-origin"),
  cellSpanWrap: document.getElementById("cell-span-wrap"),
  optCellSpan: document.getElementById("opt-cell-span"),
  toolHint: document.getElementById("tool-hint"),
  optShowGrid: document.getElementById("opt-show-grid"),
  optShowBoxes: document.getElementById("opt-show-boxes"),
  optGridColor: document.getElementById("opt-grid-color"),
  optLockSquare: document.getElementById("opt-lock-square"),
  tuneCellW: document.getElementById("tune-cell-w"),
  tuneCellH: document.getElementById("tune-cell-h"),
  tuneOffX: document.getElementById("tune-off-x"),
  tuneOffY: document.getElementById("tune-off-y"),
  inspectorReadout: document.getElementById("inspector-readout"),
  optAnnMode: document.getElementById("opt-ann-mode"),
  optIncludeEdges: document.getElementById("opt-include-edges"),
  trainingPreview: document.getElementById("training-preview"),
  btnIncludeTraining: document.getElementById("btn-include-training"),
  trainingFeedback: document.getElementById("training-feedback"),
  btnDownloadSingleTraining: document.getElementById("btn-download-single-training"),
  btnModalDownloadJson: document.getElementById("btn-modal-download-json"),
  btnModalDownloadDd2vtt: document.getElementById("btn-modal-download-dd2vtt"),
  btnCopyVtt: document.getElementById("btn-copy-vtt"),
};

function switchView(name) {
  const isParse = name === "parse" && state.canWrite;
  els.viewBrowse.classList.toggle("is-active", !isParse);
  els.viewParse.classList.toggle("is-active", isParse);
  els.tabBrowse.classList.toggle("is-active", !isParse);
  els.tabParse.classList.toggle("is-active", isParse);
}

function applyReadOnlyUI() {
  const ro = !state.canWrite;
  els.tabParse.hidden = ro;
  document.querySelectorAll('[data-jump="parse"]').forEach((btn) => {
    btn.hidden = ro;
  });
  els.btnParseSubmit.disabled = ro;
  if (ro) {
    switchView("browse");
    els.parseProgress.textContent =
      "Parsing new images is restricted to authorized admins on this hosted deployment.";
  } else {
    els.parseProgress.textContent = "";
  }
  els.pillPredictor.textContent = ro
    ? `Model: ${state.config.predictorMode || "builtin"} (read-only)`
    : `Model: ${state.config.predictorMode || "builtin"}`;
}

function drawGridOverlay(canvas, img, vtt, boxes, options = {}) {
  const {
    showGrid = true,
    showBoxes = false,
    gridColor = "#10b981",
    maxWidth = 1200,
    selectionRect = null,
  } = options;

  const naturalW = img.naturalWidth || vtt.imageWidth || 800;
  const naturalH = img.naturalHeight || vtt.imageHeight || 600;
  const scale = naturalW > maxWidth ? maxWidth / naturalW : 1;
  const drawW = Math.max(1, Math.round(naturalW * scale));
  const drawH = Math.max(1, Math.round(naturalH * scale));

  canvas.width = drawW;
  canvas.height = drawH;
  const ctx = canvas.getContext("2d");
  ctx.clearRect(0, 0, drawW, drawH);
  ctx.drawImage(img, 0, 0, drawW, drawH);

  if (showGrid && vtt && vtt.cellWidth > 0 && vtt.cellHeight > 0) {
    const cw = vtt.cellWidth * scale;
    const ch = vtt.cellHeight * scale;
    const ox = (vtt.cellOffsetX || 0) * scale;
    const oy = (vtt.cellOffsetY || 0) * scale;

    ctx.save();
    ctx.strokeStyle = gridColor;
    ctx.globalAlpha = 0.78;
    ctx.lineWidth = Math.max(1, Math.min(2, drawW / 550));
    ctx.beginPath();

    for (let x = ox; x <= drawW + 0.5; x += cw) {
      const px = Math.round(x) + 0.5;
      ctx.moveTo(px, 0);
      ctx.lineTo(px, drawH);
    }
    for (let y = oy; y <= drawH + 0.5; y += ch) {
      const py = Math.round(y) + 0.5;
      ctx.moveTo(0, py);
      ctx.lineTo(drawW, py);
    }
    ctx.stroke();
    ctx.restore();
  }

  if (showBoxes && Array.isArray(boxes) && boxes.length > 0) {
    ctx.save();
    ctx.strokeStyle = "#f59e0b";
    ctx.globalAlpha = 0.85;
    ctx.lineWidth = 1.5;
    for (const b of boxes) {
      const x = b.xMin * drawW;
      const y = b.yMin * drawH;
      const w = (b.xMax - b.xMin) * drawW;
      const h = (b.yMax - b.yMin) * drawH;
      ctx.strokeRect(x, y, w, h);
    }
    ctx.restore();
  }

  // Live rubber-band selection box during manual cell calibration
  if (selectionRect) {
    const rx = Math.min(selectionRect.x1, selectionRect.x2) * scale;
    const ry = Math.min(selectionRect.y1, selectionRect.y2) * scale;
    const rw = Math.abs(selectionRect.x2 - selectionRect.x1) * scale;
    const rh = Math.abs(selectionRect.y2 - selectionRect.y1) * scale;
    const span = parseInt(els.optCellSpan.value, 10) || 1;

    ctx.save();
    ctx.fillStyle = "rgba(245, 158, 11, 0.18)";
    ctx.strokeStyle = "#f59e0b";
    ctx.lineWidth = 2;
    ctx.fillRect(rx, ry, rw, rh);
    ctx.strokeRect(rx, ry, rw, rh);

    // Draw internal cell subdivisions inside the calibration box
    if (span > 1 && rw > 12 && rh > 12) {
      ctx.setLineDash([4, 4]);
      ctx.beginPath();
      for (let i = 1; i < span; i++) {
        ctx.moveTo(rx + (rw * i) / span, ry);
        ctx.lineTo(rx + (rw * i) / span, ry + rh);
        ctx.moveTo(rx, ry + (rh * i) / span);
        ctx.lineTo(rx + rw, ry + (rh * i) / span);
      }
      ctx.stroke();
    }
    ctx.restore();
  }

  return scale;
}

function withTokenQuery(url) {
  if (!state.idToken || state.config.authMode !== "all") return url;
  const sep = url.includes("?") ? "&" : "?";
  return `${url}${sep}token=${encodeURIComponent(state.idToken)}`;
}

async function authFetch(url, options = {}) {
  const headers = new Headers(options.headers || {});
  if (state.firebaseAuth && state.firebaseAuth.currentUser) {
    state.idToken = await state.firebaseAuth.currentUser.getIdToken();
  }
  if (state.idToken) {
    headers.set("Authorization", `Bearer ${state.idToken}`);
  }
  return fetch(url, { ...options, headers });
}

function buildDownloadUrl(mapId, format, vtt) {
  const params = new URLSearchParams();
  params.set("format", format);
  if (vtt) {
    if (vtt.cellWidth > 0) params.set("cellWidth", String(vtt.cellWidth));
    if (vtt.cellHeight > 0) params.set("cellHeight", String(vtt.cellHeight));
    if (vtt.cellOffsetX >= 0) params.set("cellOffsetX", String(vtt.cellOffsetX));
    if (vtt.cellOffsetY >= 0) params.set("cellOffsetY", String(vtt.cellOffsetY));
  }
  return withTokenQuery(`/api/maps/${encodeURIComponent(mapId)}/vtt?${params.toString()}`);
}

function updateTrainingCounter() {
  const trainingTotal = state.maps.filter((m) => m.includedInTraining).length;
  els.trainingCount.textContent = String(trainingTotal);
  els.btnDownloadTrainingManifest.href = withTokenQuery("/api/training-data?download=jsonl");
  els.btnDownloadTrainingManifest.hidden = trainingTotal === 0;
}

function renderBrowseGallery() {
  updateTrainingCounter();

  const query = els.searchMaps.value.trim().toLowerCase();
  state.filteredMaps = state.maps.filter((m) => {
    if (state.trainingOnly && !m.includedInTraining) return false;
    if (!query) return true;
    return (
      (m.title || "").toLowerCase().includes(query) ||
      (m.filename || "").toLowerCase().includes(query)
    );
  });

  els.mapCount.textContent = `${state.filteredMaps.length} ${
    state.filteredMaps.length === 1 ? "map" : "maps"
  }`;

  els.mapsGrid.innerHTML = "";
  if (state.filteredMaps.length === 0) {
    const empty = document.createElement("div");
    empty.className = "empty-state";
    empty.textContent = state.trainingOnly
      ? "No images included in training data yet. Click 'Label / Inspect' on any map to label its gridlines and add it."
      : "No maps found in storage yet. Use 'Parse Image' to upload your first map.";
    els.mapsGrid.appendChild(empty);
    return;
  }

  for (const mapItem of state.filteredMaps) {
    const card = document.createElement("article");
    card.className = "map-card";

    const preview = document.createElement("div");
    preview.className = "card-preview";
    preview.title = "Click to label gridlines and export training / VTT data";
    const canvas = document.createElement("canvas");
    preview.appendChild(canvas);
    if (mapItem.includedInTraining) {
      const badge = document.createElement("span");
      badge.className = "card-badge";
      badge.textContent = "Training Data";
      preview.appendChild(badge);
    }
    preview.addEventListener("click", () => openInspector(mapItem));

    const img = new Image();
    img.crossOrigin = "anonymous";
    img.onload = () => {
      drawGridOverlay(canvas, img, mapItem.vtt, mapItem.predictedBBoxes, {
        showGrid: state.showCardGrids,
        maxWidth: 640,
      });
    };
    img.src = withTokenQuery(mapItem.imageUrl);

    const body = document.createElement("div");
    body.className = "card-body";

    const title = document.createElement("h3");
    title.className = "card-title";
    title.textContent = mapItem.title || mapItem.filename;
    title.title = mapItem.filename;

    const meta = document.createElement("div");
    meta.className = "card-meta";
    const vtt = mapItem.vtt || {};
    meta.innerHTML = `
      <span>${vtt.columns || "?"} &times; ${vtt.rows || "?"} grid</span>
      <span>${vtt.cellWidth || "?"}&times;${vtt.cellHeight || "?"} px/cell</span>
      <span>${vtt.imageWidth || "?"}&times;${vtt.imageHeight || "?"}</span>
    `;

    const actions = document.createElement("div");
    actions.className = "card-actions";

    const inspectBtn = document.createElement("button");
    inspectBtn.type = "button";
    inspectBtn.className = "btn btn-secondary btn-sm";
    inspectBtn.textContent = mapItem.includedInTraining ? "Edit Labels" : "Label / Inspect";
    inspectBtn.addEventListener("click", () => openInspector(mapItem));

    const vttLink = document.createElement("a");
    vttLink.className = "btn btn-primary btn-sm";
    vttLink.href = buildDownloadUrl(mapItem.id, "json", mapItem.vtt);
    vttLink.download = "";
    vttLink.textContent = "VTT JSON";

    const dd2Link = document.createElement("a");
    dd2Link.className = "btn btn-ghost btn-sm";
    dd2Link.href = buildDownloadUrl(mapItem.id, "dd2vtt", mapItem.vtt);
    dd2Link.download = "";
    dd2Link.textContent = ".dd2vtt";

    actions.append(inspectBtn, vttLink, dd2Link);
    body.append(title, meta, actions);
    card.append(preview, body);
    els.mapsGrid.appendChild(card);
  }
}

function getTunedVTT() {
  if (!state.activeMap) return null;
  const base = state.activeMap.vtt || {};
  const cellWidth = Math.max(4, parseInt(els.tuneCellW.value, 10) || base.cellWidth || 70);
  const cellHeight = Math.max(4, parseInt(els.tuneCellH.value, 10) || base.cellHeight || 70);
  const cellOffsetX = Math.max(0, parseInt(els.tuneOffX.value, 10) || 0);
  const cellOffsetY = Math.max(0, parseInt(els.tuneOffY.value, 10) || 0);
  const imageWidth = base.imageWidth || (state.activeImage ? state.activeImage.naturalWidth : 0);
  const imageHeight = base.imageHeight || (state.activeImage ? state.activeImage.naturalHeight : 0);
  const columns = imageWidth > 0 ? Math.max(1, Math.round((imageWidth - cellOffsetX) / cellWidth)) : 0;
  const rows = imageHeight > 0 ? Math.max(1, Math.round((imageHeight - cellOffsetY) / cellHeight)) : 0;

  return {
    imageWidth,
    imageHeight,
    cellWidth,
    cellHeight,
    cellOffsetX,
    cellOffsetY,
    columns,
    rows,
  };
}

function updateTrainingPreview(tuned) {
  if (!tuned) return;
  const mode = els.optAnnMode.value;
  const includeEdges = els.optIncludeEdges.checked;
  let estBoxes = 0;
  if (mode === "lines") {
    estBoxes = Math.max(0, tuned.columns - 1) + Math.max(0, tuned.rows - 1);
  } else {
    const effC = includeEdges || tuned.columns <= 2 ? tuned.columns : tuned.columns - 2;
    const effR = includeEdges || tuned.rows <= 2 ? tuned.rows : tuned.rows - 2;
    estBoxes = Math.max(0, effC * effR);
  }
  const totalCells = tuned.columns * tuned.rows;
  const shardNote =
    mode === "cell" && totalCells > 500
      ? " • Exceeds 500 boxes (flagged for auto-sharding)"
      : " • Ready for Vertex AI & Offline Trainer";
  els.trainingPreview.textContent = `Generates ${estBoxes} ${mode} annotations${shardNote}`;
}

function redrawInspector(selectionRect = null) {
  if (!state.activeMap || !state.activeImage) return;
  const tuned = getTunedVTT();
  state.activeCanvasScale = drawGridOverlay(
    els.inspectorCanvas,
    state.activeImage,
    tuned,
    state.activeMap.predictedBBoxes,
    {
      showGrid: els.optShowGrid.checked,
      showBoxes: els.optShowBoxes.checked,
      gridColor: els.optGridColor.value,
      maxWidth: 1400,
      selectionRect,
    }
  );

  els.inspectorReadout.innerHTML = `
    <div><strong>Dimensions:</strong> ${tuned.imageWidth} &times; ${tuned.imageHeight} px</div>
    <div><strong>Grid Size:</strong> ${tuned.columns} cols &times; ${tuned.rows} rows</div>
    <div><strong>Status:</strong> ${
      state.activeMap.includedInTraining ? "Included in training data" : state.activeMap.backend || "predicted"
    }</div>
  `;

  updateTrainingPreview(tuned);

  if (state.activeMap.id) {
    els.btnModalDownloadJson.href = buildDownloadUrl(state.activeMap.id, "json", tuned);
    els.btnModalDownloadDd2vtt.href = buildDownloadUrl(state.activeMap.id, "dd2vtt", tuned);
  }
}

function setManualTool(tool) {
  state.manualTool = tool;
  const isDraw = tool === "draw-cell";
  els.toolDrawCell.classList.toggle("is-active", isDraw);
  els.toolDragOrigin.classList.toggle("is-active", !isDraw);
  els.cellSpanWrap.hidden = !isDraw;
  els.inspectorCanvas.classList.toggle("tool-grab", !isDraw);
  updateToolHint();
}

function updateToolHint() {
  if (state.manualTool === "draw-cell") {
    const span = els.optCellSpan.value;
    els.toolHint.textContent = `Click & drag across ${span}x${span} grid squares on the map to calibrate cell size & offset.`;
  } else {
    els.toolHint.textContent = "Click & drag anywhere on the map to align the gridlines with the image.";
  }
}

function canvasPointerToImagePx(evt) {
  const rect = els.inspectorCanvas.getBoundingClientRect();
  const imgW = state.activeImage ? state.activeImage.naturalWidth : els.inspectorCanvas.width;
  const imgH = state.activeImage ? state.activeImage.naturalHeight : els.inspectorCanvas.height;
  const x = ((evt.clientX - rect.left) / rect.width) * imgW;
  const y = ((evt.clientY - rect.top) / rect.height) * imgH;
  return {
    x: Math.max(0, Math.min(imgW, x)),
    y: Math.max(0, Math.min(imgH, y)),
  };
}

function setupCanvasLabeling() {
  const canvas = els.inspectorCanvas;

  canvas.addEventListener("pointerdown", (e) => {
    if (!state.activeImage || !state.activeMap) return;
    canvas.setPointerCapture(e.pointerId);
    const pt = canvasPointerToImagePx(e);
    const tuned = getTunedVTT();
    state.dragState = {
      tool: state.manualTool,
      startX: pt.x,
      startY: pt.y,
      origOffX: tuned.cellOffsetX,
      origOffY: tuned.cellOffsetY,
      cellW: tuned.cellWidth,
      cellH: tuned.cellHeight,
    };
    if (state.manualTool === "drag-origin") {
      canvas.classList.add("tool-grabbing");
    }
  });

  canvas.addEventListener("pointermove", (e) => {
    if (!state.dragState) return;
    const pt = canvasPointerToImagePx(e);
    if (state.dragState.tool === "drag-origin") {
      const dx = pt.x - state.dragState.startX;
      const dy = pt.y - state.dragState.startY;
      const cw = Math.max(4, state.dragState.cellW);
      const ch = Math.max(4, state.dragState.cellH);
      const newOffX = ((Math.round(state.dragState.origOffX + dx) % cw) + cw) % cw;
      const newOffY = ((Math.round(state.dragState.origOffY + dy) % ch) + ch) % ch;
      els.tuneOffX.value = String(newOffX);
      els.tuneOffY.value = String(newOffY);
      redrawInspector();
    } else {
      redrawInspector({
        x1: state.dragState.startX,
        y1: state.dragState.startY,
        x2: pt.x,
        y2: pt.y,
      });
    }
  });

  const finishDrag = (e) => {
    if (!state.dragState) return;
    const ds = state.dragState;
    state.dragState = null;
    canvas.classList.remove("tool-grabbing");
    if (canvas.hasPointerCapture(e.pointerId)) {
      canvas.releasePointerCapture(e.pointerId);
    }

    if (ds.tool === "draw-cell") {
      const pt = canvasPointerToImagePx(e);
      const rawW = Math.abs(pt.x - ds.startX);
      const rawH = Math.abs(pt.y - ds.startY);
      const span = Math.max(1, parseInt(els.optCellSpan.value, 10) || 1);

      if (rawW >= 8 && rawH >= 8) {
        let cw = Math.max(4, Math.round(rawW / span));
        let ch = Math.max(4, Math.round(rawH / span));
        if (els.optLockSquare.checked) {
          const avg = Math.max(4, Math.round((rawW + rawH) / (2 * span)));
          cw = avg;
          ch = avg;
        }
        const left = Math.min(ds.startX, pt.x);
        const top = Math.min(ds.startY, pt.y);
        const offX = ((Math.round(left) % cw) + cw) % cw;
        const offY = ((Math.round(top) % ch) + ch) % ch;

        els.tuneCellW.value = String(cw);
        els.tuneCellH.value = String(ch);
        els.tuneOffX.value = String(offX);
        els.tuneOffY.value = String(offY);
      }
      redrawInspector();
    }
  };

  canvas.addEventListener("pointerup", finishDrag);
  canvas.addEventListener("pointercancel", finishDrag);
}

function openInspector(mapItem, overrideImageSrc = null) {
  state.activeMap = mapItem;
  els.inspectorTitle.textContent = mapItem.title || mapItem.filename;
  els.inspectorSubtitle.textContent = `${mapItem.filename} • ${mapItem.source || "Storage"}`;

  const vtt = mapItem.vtt || {};
  els.tuneCellW.value = vtt.cellWidth || 70;
  els.tuneCellH.value = vtt.cellHeight || 70;
  els.tuneOffX.value = vtt.cellOffsetX || 0;
  els.tuneOffY.value = vtt.cellOffsetY || 0;
  els.optAnnMode.value = mapItem.annotationMode === "lines" ? "lines" : "cell";

  els.trainingFeedback.hidden = true;
  els.trainingFeedback.classList.remove("is-error");
  if (mapItem.includedInTraining && mapItem.id) {
    els.btnIncludeTraining.textContent = "Update Image in Training Data";
    els.btnDownloadSingleTraining.href = withTokenQuery(
      `/api/maps/${encodeURIComponent(mapItem.id)}/training-data`
    );
    els.btnDownloadSingleTraining.hidden = false;
  } else {
    els.btnIncludeTraining.textContent = "Include Image in Training Data";
    els.btnDownloadSingleTraining.hidden = true;
  }

  // Disable saving training data if user lacks write permission or map wasn't saved
  const canPersist = Boolean(mapItem.id && mapItem.imageUrl) && state.canWrite;
  els.btnIncludeTraining.disabled = !canPersist;
  els.btnIncludeTraining.hidden = !state.canWrite;
  if (!state.canWrite) {
    els.trainingFeedback.textContent =
      "Adding images to training data is restricted to authorized admins on this hosted deployment. You can still calibrate gridlines and download VTT files.";
    els.trainingFeedback.hidden = false;
  } else if (!canPersist) {
    els.trainingFeedback.textContent =
      "Enable 'Save parsed map to storage library' before adding an uploaded map to training data.";
    els.trainingFeedback.hidden = false;
  }

  const img = new Image();
  img.crossOrigin = "anonymous";
  img.onload = () => {
    state.activeImage = img;
    redrawInspector();
  };
  img.src = overrideImageSrc || withTokenQuery(mapItem.imageUrl);

  els.modal.hidden = false;
}

function closeInspector() {
  els.modal.hidden = true;
}

async function includeActiveMapInTrainingData() {
  if (!state.activeMap || !state.activeMap.id) return;
  const tuned = getTunedVTT();
  if (!tuned) return;

  els.btnIncludeTraining.disabled = true;
  els.trainingFeedback.hidden = true;
  els.trainingFeedback.classList.remove("is-error");

  try {
    if (state.config.authMode !== "off" && !state.authUser) {
      await signInWithGoogle();
      if (!state.authUser) {
        throw new Error("Sign in with Google is required to save training data.");
      }
    }

    const res = await authFetch(
      `/api/maps/${encodeURIComponent(state.activeMap.id)}/training-data`,
      {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          vtt: tuned,
          annotationMode: els.optAnnMode.value,
          includeEdges: els.optIncludeEdges.checked,
        }),
      }
    );
    const data = await res.json();
    if (!res.ok) {
      throw new Error(data.error || `HTTP ${res.status}`);
    }

    state.activeMap = data.map;
    const idx = state.maps.findIndex((m) => m.id === data.map.id);
    if (idx >= 0) {
      state.maps[idx] = data.map;
    } else {
      state.maps.unshift(data.map);
    }

    const boxCount = data.trainingDocument.boundingBoxAnnotations.length;
    const shardMsg = data.trainingDocument.needsSharding ? " (flagged for sharding)" : "";
    els.trainingFeedback.textContent = `Saved to training data! ${boxCount} ${data.trainingDocument.annotationMode} annotations created${shardMsg}.`;
    els.trainingFeedback.hidden = false;
    els.btnIncludeTraining.textContent = "Update Image in Training Data";
    els.btnDownloadSingleTraining.href = withTokenQuery(
      `/api/maps/${encodeURIComponent(data.map.id)}/training-data`
    );
    els.btnDownloadSingleTraining.hidden = false;

    redrawInspector();
    renderBrowseGallery();
  } catch (err) {
    els.trainingFeedback.textContent = `Failed to save training document: ${err.message}`;
    els.trainingFeedback.classList.add("is-error");
    els.trainingFeedback.hidden = false;
  } finally {
    els.btnIncludeTraining.disabled = false;
  }
}

function updateAuthUI() {
  const enabled = state.config.firebaseEnabled;
  els.authControls.hidden = !enabled;
  if (!enabled) {
    els.authGate.hidden = true;
    return;
  }

  const signedIn = Boolean(state.authUser);
  els.btnSignIn.hidden = signedIn;
  els.btnSignOut.hidden = !signedIn;
  els.authUserPill.hidden = !signedIn;
  if (signedIn) {
    els.authUserPill.textContent = state.authUser.email || state.authUser.displayName || "Signed in";
  }

  const gateRequired = state.config.authMode === "all" && !signedIn;
  els.authGate.hidden = !gateRequired;
}

async function refreshUserCapabilities() {
  if (!state.idToken) {
    state.canWrite = !state.config.readOnly;
    applyReadOnlyUI();
    return true;
  }
  const check = await authFetch("/api/me");
  if (!check.ok) {
    state.canWrite = false;
    applyReadOnlyUI();
    return false;
  }
  const me = await check.json();
  state.canWrite = Boolean(me.canWrite);
  applyReadOnlyUI();
  return true;
}

async function initFirebaseAuth(firebaseCfg) {
  const [{ initializeApp }, authMod] = await Promise.all([
    import("https://www.gstatic.com/firebasejs/10.14.1/firebase-app.js"),
    import("https://www.gstatic.com/firebasejs/10.14.1/firebase-auth.js"),
  ]);

  const fbApp = initializeApp(firebaseCfg);
  const auth = authMod.getAuth(fbApp);
  state.firebaseAuth = auth;
  state.firebaseAuthMod = authMod;

  return new Promise((resolve) => {
    let settled = false;
    authMod.onAuthStateChanged(auth, async (user) => {
      state.authUser = user || null;
      state.idToken = user ? await user.getIdToken() : "";
      els.authGateError.hidden = true;
      await refreshUserCapabilities();
      updateAuthUI();

      if (user || state.config.authMode !== "all") {
        await fetchMaps();
      } else {
        state.maps = [];
        renderBrowseGallery();
      }
      if (!settled) {
        settled = true;
        resolve();
      }
    });
  });
}

async function signInWithGoogle() {
  if (!state.firebaseAuth || !state.firebaseAuthMod) return;
  els.authGateError.hidden = true;
  try {
    const provider = new state.firebaseAuthMod.GoogleAuthProvider();
    const result = await state.firebaseAuthMod.signInWithPopup(state.firebaseAuth, provider);
    state.authUser = result.user;
    state.idToken = await result.user.getIdToken();

    // Verify with server (catches ALLOWED_EMAILS rejection and resolves admin canWrite)
    const ok = await refreshUserCapabilities();
    if (!ok) {
      await state.firebaseAuthMod.signOut(state.firebaseAuth);
      state.authUser = null;
      state.idToken = "";
      throw new Error("This Google account is not authorized.");
    }
    updateAuthUI();
    await fetchMaps();
  } catch (err) {
    els.authGateError.textContent = err.message || "Sign-in failed.";
    els.authGateError.hidden = false;
    updateAuthUI();
  }
}

async function signOutUser() {
  if (!state.firebaseAuth || !state.firebaseAuthMod) return;
  await state.firebaseAuthMod.signOut(state.firebaseAuth);
  state.authUser = null;
  state.idToken = "";
  state.canWrite = !state.config.readOnly;
  applyReadOnlyUI();
  updateAuthUI();
}

async function fetchConfig() {
  try {
    const res = await fetch("/api/config");
    const cfg = await res.json();
    state.config = cfg;
    state.canWrite = !cfg.readOnly;
    els.pillStorage.textContent = `Storage: ${cfg.storageMode}`;
    applyReadOnlyUI();
    updateAuthUI();

    if (cfg.firebaseEnabled && cfg.firebase) {
      await initFirebaseAuth(cfg.firebase);
    } else {
      await fetchMaps();
    }
  } catch {
    els.pillStorage.textContent = "Storage: offline";
    await fetchMaps();
  }
}

async function fetchMaps() {
  els.browseStatus.hidden = true;
  if (state.config.authMode === "all" && !state.idToken) {
    return;
  }
  try {
    const res = await authFetch("/api/maps");
    if (res.status === 401) {
      els.browseStatus.textContent = "Sign in with Google to view maps on this protected instance.";
      els.browseStatus.hidden = false;
      return;
    }
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    const data = await res.json();
    state.maps = data.maps || [];
    renderBrowseGallery();
  } catch (err) {
    els.browseStatus.textContent = `Failed to load stored maps: ${err.message}`;
    els.browseStatus.hidden = false;
  }
}

function renderParseResult(mapItem, previewBlobUrl) {
  state.lastParsedMap = mapItem;
  els.parseEmpty.hidden = true;
  els.parseResultContent.hidden = false;
  els.parseBackendPill.textContent = mapItem.backend || "detector";
  els.parseBackendPill.hidden = false;

  const vtt = mapItem.vtt || {};
  els.parseVttSummary.innerHTML = `
    <div class="stat-box"><span>Image Size</span><strong>${vtt.imageWidth} &times; ${vtt.imageHeight}</strong></div>
    <div class="stat-box"><span>Grid</span><strong>${vtt.columns} &times; ${vtt.rows}</strong></div>
    <div class="stat-box"><span>Cell Size</span><strong>${vtt.cellWidth} &times; ${vtt.cellHeight} px</strong></div>
    <div class="stat-box"><span>Offset</span><strong>(${vtt.cellOffsetX}, ${vtt.cellOffsetY}) px</strong></div>
  `;

  const imgSrc = mapItem.imageUrl ? withTokenQuery(mapItem.imageUrl) : previewBlobUrl;
  const img = new Image();
  img.onload = () => {
    drawGridOverlay(els.parseCanvas, img, vtt, mapItem.predictedBBoxes, {
      showGrid: true,
      showBoxes: false,
      maxWidth: 1000,
    });
  };
  img.src = imgSrc;

  els.btnParseDownloadJson.onclick = () => {
    if (mapItem.imageUrl) {
      window.location.href = buildDownloadUrl(mapItem.id, "json", mapItem.vtt);
    } else {
      triggerLocalJsonDownload(mapItem);
    }
  };
  els.btnParseDownloadDd2vtt.onclick = () => {
    if (mapItem.imageUrl) {
      window.location.href = buildDownloadUrl(mapItem.id, "dd2vtt", mapItem.vtt);
    } else {
      alert("Enable 'Save parsed map to storage library' to export embedded .dd2vtt files.");
    }
  };
  els.btnParseOpenInspector.onclick = () => openInspector(mapItem, imgSrc);
}

function triggerLocalJsonDownload(mapItem) {
  const blob = new Blob([JSON.stringify(mapItem.vtt, null, 2)], { type: "application/json" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = `${(mapItem.filename || "map").replace(/\.[^.]+$/, "")}.vtt.json`;
  a.click();
  URL.revokeObjectURL(url);
}

function setupEvents() {
  document.querySelectorAll("[data-view]").forEach((btn) => {
    btn.addEventListener("click", () => switchView(btn.dataset.view));
  });
  document.querySelectorAll("[data-jump]").forEach((btn) => {
    btn.addEventListener("click", () => {
      switchView(btn.dataset.jump);
      window.scrollTo({ top: 320, behavior: "smooth" });
    });
  });

  els.searchMaps.addEventListener("input", renderBrowseGallery);
  els.toggleCardGrids.addEventListener("change", (e) => {
    state.showCardGrids = e.target.checked;
    renderBrowseGallery();
  });
  els.toggleTrainingOnly.addEventListener("change", (e) => {
    state.trainingOnly = e.target.checked;
    renderBrowseGallery();
  });
  els.btnRefresh.addEventListener("click", fetchMaps);

  // Dropzone & file input
  const handleSelectedFile = (file) => {
    if (!file) return;
    els.dropzoneTitle.textContent = file.name;
    els.dropzoneSubtitle.textContent = `${(file.size / (1024 * 1024)).toFixed(2)} MB`;
    if (!els.fileNameInput.value.trim()) {
      els.fileNameInput.value = file.name;
    }
  };

  els.fileUpload.addEventListener("change", (e) => handleSelectedFile(e.target.files[0]));
  els.dropzone.addEventListener("dragover", (e) => {
    e.preventDefault();
    els.dropzone.classList.add("is-dragover");
  });
  els.dropzone.addEventListener("dragleave", () => els.dropzone.classList.remove("is-dragover"));
  els.dropzone.addEventListener("drop", (e) => {
    e.preventDefault();
    els.dropzone.classList.remove("is-dragover");
    if (e.dataTransfer.files.length > 0) {
      els.fileUpload.files = e.dataTransfer.files;
      handleSelectedFile(e.dataTransfer.files[0]);
    }
  });

  // Parse form submit
  els.parseForm.addEventListener("submit", async (e) => {
    e.preventDefault();
    const file = els.fileUpload.files[0];
    if (!file) return;

    els.btnParseSubmit.disabled = true;
    els.parseProgress.textContent = "Analyzing image for gridlines...";

    const previewUrl = URL.createObjectURL(file);
    const formData = new FormData();
    formData.append("file", file);
    if (els.fileNameInput.value.trim()) {
      formData.append("file-name", els.fileNameInput.value.trim());
    }
    formData.append("save", els.saveToStorage.checked ? "true" : "false");

    try {
      if (state.config.authMode !== "off" && !state.authUser) {
        await signInWithGoogle();
        if (!state.authUser) {
          throw new Error("Sign in with Google is required to parse and upload maps.");
        }
      }
      const res = await authFetch("/api/parse", { method: "POST", body: formData });
      const data = await res.json();
      if (!res.ok) {
        throw new Error(data.error || `HTTP ${res.status}`);
      }
      renderParseResult(data.map, previewUrl);
      els.parseProgress.textContent = "Done!";
      if (els.saveToStorage.checked) {
        await fetchMaps();
      }
    } catch (err) {
      els.parseProgress.textContent = `Error: ${err.message}`;
    } finally {
      els.btnParseSubmit.disabled = false;
    }
  });

  // Inspector controls
  els.btnCloseModal.addEventListener("click", closeInspector);
  els.modal.addEventListener("click", (e) => {
    if (e.target === els.modal) closeInspector();
  });
  document.addEventListener("keydown", (e) => {
    if (e.key === "Escape" && !els.modal.hidden) closeInspector();
  });

  els.toolDrawCell.addEventListener("click", () => setManualTool("draw-cell"));
  els.toolDragOrigin.addEventListener("click", () => setManualTool("drag-origin"));
  els.optCellSpan.addEventListener("change", updateToolHint);

  els.tuneCellW.addEventListener("input", () => {
    if (els.optLockSquare.checked) {
      els.tuneCellH.value = els.tuneCellW.value;
    }
    redrawInspector();
  });
  els.tuneCellH.addEventListener("input", () => {
    if (els.optLockSquare.checked) {
      els.tuneCellW.value = els.tuneCellH.value;
    }
    redrawInspector();
  });

  [
    els.optShowGrid,
    els.optShowBoxes,
    els.optGridColor,
    els.tuneOffX,
    els.tuneOffY,
    els.optAnnMode,
    els.optIncludeEdges,
  ].forEach((input) => input.addEventListener("input", () => redrawInspector()));

  els.btnIncludeTraining.addEventListener("click", includeActiveMapInTrainingData);

  els.btnCopyVtt.addEventListener("click", async () => {
    const tuned = getTunedVTT();
    if (!tuned) return;
    try {
      await navigator.clipboard.writeText(JSON.stringify(tuned, null, 2));
      els.btnCopyVtt.textContent = "Copied!";
      setTimeout(() => {
        els.btnCopyVtt.textContent = "Copy VTT JSON to Clipboard";
      }, 1500);
    } catch {
      els.btnCopyVtt.textContent = "Copy failed";
    }
  });

  els.btnSignIn.addEventListener("click", signInWithGoogle);
  els.btnGateSignIn.addEventListener("click", signInWithGoogle);
  els.btnSignOut.addEventListener("click", signOutUser);

  setupCanvasLabeling();
}

// Route initial tab based on URL path
if (window.location.pathname === "/parse" || window.location.pathname === "/submit-map") {
  switchView("parse");
}

setupEvents();
fetchConfig();
