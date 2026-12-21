(() => {
  "use strict";

  const $ = (id) => document.getElementById(id);

  let state = null;
  let lastCoverPath = "";
  let previewEntries = [];
  let previewSelected = new Set();
  let lastCheckedIdx = null;
  let expandedAlbums = new Set();
  let dragFromIndex = null;
  let toastTimer = null;

  function showToast(msg, isError = false) {
    const el = $("toast");
    el.textContent = msg;
    el.classList.toggle("is-error", isError);
    el.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(() => { el.hidden = true; }, 3500);
  }

  async function api(url, opts = {}) {
    const headers = opts.body ? { "Content-Type": "application/json" } : {};
    const res = await fetch(url, {
      method: opts.method || (opts.body ? "POST" : "GET"),
      headers,
      body: opts.body ? JSON.stringify(opts.body) : undefined,
    });
    const data = await res.json().catch(() => ({}));
    if (!res.ok || data.ok === false) {
      throw new Error(data.error || `Request failed (${res.status})`);
    }
    return data;
  }

  async function runAction(fn, successMsg) {
    try {
      const res = await fn();
      if (successMsg) showToast(successMsg);
      return res;
    } catch (err) {
      showToast(err.message, true);
      return null;
    }
  }

  function render() {
    if (!state) return;
    const isRadioMode = state.mode === "internet_radio";

    $("mode-queue-btn").setAttribute("aria-pressed", String(!isRadioMode));
    $("mode-radio-btn").setAttribute("aria-pressed", String(isRadioMode));
    $("view-queue").hidden = isRadioMode;
    $("view-radio").hidden = !isRadioMode;

    $("volume-slider").value = state.volume;
    $("volume-value").textContent = `${state.volume}%`;
    $("toggle-local-radio").checked = !!state.local_radio;
    $("btn-skip").disabled = isRadioMode;
    $("radio-preserved-count").textContent = String(state.queue_total || 0);

    renderNowPlaying(isRadioMode);
    renderQueue();
    renderStations();
  }

  function renderNowPlaying(isRadioMode) {
    const statusEl = $("np-status");
    const sourceEl = $("np-source");
    const titleEl = $("np-title");
    const subEl = $("np-subtitle");
    const coverEl = $("np-cover");
    const placeholderEl = $("np-placeholder");

    if (state.playing) {
      statusEl.textContent = isRadioMode ? "Live Radio" : "Playing";
      statusEl.className = "badge badge-live";
    } else {
      statusEl.textContent = "Stopped";
      statusEl.className = "badge badge-muted";
    }

    if (isRadioMode) {
      coverEl.hidden = true;
      placeholderEl.hidden = false;
      lastCoverPath = "";
      if (state.station) {
        if (state.station_track) {
          titleEl.textContent = state.station_track;
          subEl.textContent = state.station.genre
            ? `${state.station.name} · ${state.station.genre}`
            : state.station.name;
        } else {
          titleEl.textContent = state.station.name;
          subEl.textContent = state.station.genre || state.station.url;
        }
        sourceEl.textContent = "Internet Radio";
        sourceEl.hidden = false;
      } else {
        titleEl.textContent = "No station selected";
        subEl.textContent = "Pick a preset station below to start streaming.";
        sourceEl.hidden = true;
      }
      return;
    }

    const current = state.queue && state.queue.length > 0 ? state.queue[0] : null;
    if (!current) {
      titleEl.textContent = "Queue is empty";
      subEl.textContent = "Add local albums, tracks, or a yt-dlp playlist.";
      sourceEl.hidden = true;
      coverEl.hidden = true;
      placeholderEl.hidden = false;
      lastCoverPath = "";
      return;
    }

    titleEl.textContent = current.title;
    const remaining = Math.max(0, (state.queue_total || 1) - 1);
    subEl.textContent = state.local_radio
      ? "Local Shuffle Radio enabled"
      : `${remaining} more track${remaining === 1 ? "" : "s"} in queue`;
    sourceEl.textContent = current.source === "ytdlp" ? "yt-dlp" : "Local";
    sourceEl.hidden = false;

    if (current.path !== lastCoverPath) {
      lastCoverPath = current.path;
      coverEl.hidden = true;
      placeholderEl.hidden = false;
      coverEl.src = `/api/cover/current?t=${encodeURIComponent(current.path)}`;
    }
  }

  $("np-cover").addEventListener("load", () => {
    $("np-cover").hidden = false;
    $("np-placeholder").hidden = true;
  });
  $("np-cover").addEventListener("error", () => {
    $("np-cover").hidden = true;
    $("np-placeholder").hidden = false;
  });

  function renderQueue() {
    const list = $("queue-list");
    const items = state.queue || [];
    $("queue-count").textContent = String(state.queue_total || 0);
    list.innerHTML = "";

    if (items.length === 0) {
      const empty = document.createElement("div");
      empty.className = "empty-state";
      empty.textContent = "No tracks queued.";
      list.appendChild(empty);
      return;
    }

    items.forEach((item, pos) => {
      const row = document.createElement("div");
      row.className = "queue-item" + (item.is_current ? " is-current" : "");
      row.setAttribute("role", "listitem");

      if (!item.is_current) {
        row.draggable = true;
        row.addEventListener("dragstart", () => {
          dragFromIndex = item.index;
          row.classList.add("dragging");
        });
        row.addEventListener("dragend", () => {
          dragFromIndex = null;
          row.classList.remove("dragging");
        });
        row.addEventListener("dragover", (e) => {
          if (dragFromIndex !== null && dragFromIndex !== item.index) {
            e.preventDefault();
            row.classList.add("drag-over");
          }
        });
        row.addEventListener("dragleave", () => row.classList.remove("drag-over"));
        row.addEventListener("drop", (e) => {
          e.preventDefault();
          row.classList.remove("drag-over");
          if (dragFromIndex !== null && dragFromIndex !== item.index) {
            const from = dragFromIndex;
            dragFromIndex = null;
            runAction(() => api("/api/queue/move", { body: { from, to: item.index } }));
          }
        });
      }

      const handle = document.createElement("span");
      handle.className = "drag-handle";
      handle.textContent = item.is_current ? "▶" : "⋮⋮";
      row.appendChild(handle);

      const titleBtn = document.createElement("button");
      titleBtn.type = "button";
      titleBtn.className = "queue-title-btn";
      titleBtn.textContent = item.title;
      titleBtn.title = `Play "${item.title}" now`;
      titleBtn.addEventListener("click", () => {
        runAction(() => api("/api/queue/play", { body: { index: item.index } }));
      });
      row.appendChild(titleBtn);

      const srcBadge = document.createElement("span");
      srcBadge.className = "badge badge-muted";
      srcBadge.textContent = item.source === "ytdlp" ? "yt-dlp" : "local";
      row.appendChild(srcBadge);

      if (!item.is_current) {
        const actions = document.createElement("div");
        actions.className = "btn-group";

        if (pos > 1) {
          const up = makeBtn("↑", "Move up", () =>
            runAction(() => api("/api/queue/move", { body: { from: item.index, to: item.index - 1 } }))
          );
          actions.appendChild(up);
        }
        if (pos < items.length - 1) {
          const down = makeBtn("↓", "Move down", () =>
            runAction(() => api("/api/queue/move", { body: { from: item.index, to: item.index + 1 } }))
          );
          actions.appendChild(down);
        }
        const rm = makeBtn("✕", "Remove", () =>
          runAction(() => api("/api/queue/remove", { body: { index: item.index } }))
        );
        rm.classList.add("btn-danger");
        actions.appendChild(rm);
        row.appendChild(actions);
      }

      list.appendChild(row);
    });
  }

  function makeBtn(label, title, onClick, extraClass = "") {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = `btn btn-sm ${extraClass}`.trim();
    btn.textContent = label;
    if (title) btn.title = title;
    btn.addEventListener("click", onClick);
    return btn;
  }

  // --- Topbar & Now Playing controls ---
  $("mode-queue-btn").addEventListener("click", () => {
    runAction(() => api("/api/mode", { body: { mode: "queue" } }));
  });
  $("mode-radio-btn").addEventListener("click", () => {
    runAction(() => api("/api/mode", { body: { mode: "internet_radio" } }));
  });
  $("btn-return-queue").addEventListener("click", () => {
    runAction(() => api("/api/mode", { body: { mode: "queue" } }));
  });

  $("btn-play").addEventListener("click", () => runAction(() => api("/api/player/play", { body: {} })));
  $("btn-stop").addEventListener("click", () => runAction(() => api("/api/player/stop", { body: {} })));
  $("btn-skip").addEventListener("click", () => runAction(() => api("/api/player/skip", { body: {} })));

  let volTimeout = null;
  $("volume-slider").addEventListener("input", (e) => {
    const v = Number(e.target.value);
    $("volume-value").textContent = `${v}%`;
    clearTimeout(volTimeout);
    volTimeout = setTimeout(() => {
      runAction(() => api("/api/player/volume", { body: { volume: v } }));
    }, 80);
  });

  $("toggle-local-radio").addEventListener("change", (e) => {
    runAction(() => api("/api/player/local-radio", { body: { enabled: e.target.checked } }));
  });
  $("btn-clear-upcoming").addEventListener("click", () => {
    runAction(() => api("/api/queue/clear", { body: { all: false } }), "Cleared upcoming tracks");
  });
  $("btn-clear-all").addEventListener("click", () => {
    runAction(() => api("/api/queue/clear", { body: { all: true } }), "Cleared queue");
  });

  // --- Media Tabs ---
  document.querySelectorAll(".tab-btn").forEach((btn) => {
    btn.addEventListener("click", () => {
      const target = btn.dataset.tab;
      document.querySelectorAll(".tab-btn").forEach((b) => {
        const active = b === btn;
        b.classList.toggle("active", active);
        b.setAttribute("aria-selected", String(active));
      });
      ["albums", "tracks", "dlp"].forEach((name) => {
        $(`tab-${name}`).hidden = name !== target;
      });
      if (target === "albums") loadAlbums($("album-search-input").value);
      if (target === "tracks") loadTracks($("track-search-input").value);
    });
  });

  // --- Local Albums ---
  async function loadAlbums(query = "") {
    const data = await runAction(() => api(`/api/library/albums?q=${encodeURIComponent(query)}`));
    if (!data) return;
    const list = $("albums-list");
    const empty = $("albums-empty");
    list.innerHTML = "";
    if (!data.available) {
      empty.textContent = "No media.db loaded. Local library browsing is unavailable.";
      empty.hidden = false;
      return;
    }
    if (!data.albums || data.albums.length === 0) {
      empty.textContent = "No local albums found.";
      empty.hidden = false;
      return;
    }
    empty.hidden = true;

    data.albums.forEach((album) => {
      const card = document.createElement("div");
      card.className = "media-card";

      const row = document.createElement("div");
      row.className = "media-card-row";

      const info = document.createElement("div");
      info.className = "media-card-info";
      const title = document.createElement("div");
      title.className = "media-card-title";
      title.textContent = album.name;
      const sub = document.createElement("div");
      sub.className = "media-card-sub";
      sub.textContent = `${album.artist || "Unknown Artist"} · ${album.track_count} track${album.track_count === 1 ? "" : "s"}`;
      if (album.is_folder) {
        const tag = document.createElement("span");
        tag.className = "badge badge-muted";
        tag.textContent = "Folder";
        sub.appendChild(tag);
      }
      info.append(title, sub);

      const actions = document.createElement("div");
      actions.className = "btn-group";
      const tracksBox = document.createElement("div");
      tracksBox.className = "album-tracks";
      tracksBox.hidden = !expandedAlbums.has(album.key);

      const toggleBtn = makeBtn(tracksBox.hidden ? "Tracks" : "Hide", "Show album tracks", async () => {
        if (tracksBox.hidden) {
          expandedAlbums.add(album.key);
          tracksBox.hidden = false;
          toggleBtn.textContent = "Hide";
          if (!tracksBox.dataset.loaded) {
            await populateAlbumTracks(album.key, tracksBox);
          }
        } else {
          expandedAlbums.delete(album.key);
          tracksBox.hidden = true;
          toggleBtn.textContent = "Tracks";
        }
      });

      const qEnd = makeBtn("Queue", "Add album to end of queue", () => queueAlbum(album.key, "end"), "btn-primary");
      const qNext = makeBtn("Next", "Play album next", () => queueAlbum(album.key, "next"));
      const qNow = makeBtn("Now", "Play album now", () => queueAlbum(album.key, "now"));

      actions.append(toggleBtn, qEnd, qNext, qNow);
      row.append(info, actions);
      card.append(row, tracksBox);
      list.appendChild(card);

      if (!tracksBox.hidden) {
        populateAlbumTracks(album.key, tracksBox);
      }
    });
  }

  async function populateAlbumTracks(albumKey, container) {
    container.textContent = "Loading...";
    const data = await runAction(() => api(`/api/library/album?key=${encodeURIComponent(albumKey)}`));
    if (!data) return;
    container.dataset.loaded = "1";
    container.innerHTML = "";
    (data.tracks || []).forEach((t) => {
      const row = document.createElement("div");
      row.className = "album-track-row";
      const name = document.createElement("span");
      name.textContent = t.human;
      const btns = document.createElement("div");
      btns.className = "btn-group";
      btns.append(
        makeBtn("Queue", "", () => queueTracks([t.id], "end")),
        makeBtn("Next", "", () => queueTracks([t.id], "next")),
        makeBtn("Now", "", () => queueTracks([t.id], "now"))
      );
      row.append(name, btns);
      container.appendChild(row);
    });
  }

  async function queueAlbum(albumKey, position) {
    const res = await runAction(
      () => api("/api/library/queue", { body: { album_key: albumKey, position } }),
      null
    );
    if (res) showToast(`Queued ${res.queued} track(s)`);
  }

  async function queueTracks(trackIds, position) {
    const res = await runAction(
      () => api("/api/library/queue", { body: { track_ids: trackIds, position } }),
      null
    );
    if (res) showToast(`Queued ${res.queued} track(s)`);
  }

  $("album-search-form").addEventListener("submit", (e) => {
    e.preventDefault();
    loadAlbums($("album-search-input").value);
  });

  // --- Local Tracks ---
  async function loadTracks(query = "") {
    const data = await runAction(() => api(`/api/library/tracks?q=${encodeURIComponent(query)}`));
    if (!data) return;
    const list = $("tracks-list");
    const empty = $("tracks-empty");
    list.innerHTML = "";
    if (!data.available) {
      empty.textContent = "No media.db loaded. Local library browsing is unavailable.";
      empty.hidden = false;
      return;
    }
    if (!data.tracks || data.tracks.length === 0) {
      empty.textContent = "No matching tracks found.";
      empty.hidden = false;
      return;
    }
    empty.hidden = true;

    data.tracks.forEach((t) => {
      const card = document.createElement("div");
      card.className = "media-card";
      const row = document.createElement("div");
      row.className = "media-card-row";
      const info = document.createElement("div");
      info.className = "media-card-info";
      const title = document.createElement("div");
      title.className = "media-card-title";
      title.textContent = t.human;
      const sub = document.createElement("div");
      sub.className = "media-card-sub";
      sub.textContent = t.album || "Single / Untagged";
      info.append(title, sub);

      const actions = document.createElement("div");
      actions.className = "btn-group";
      actions.append(
        makeBtn("Queue", "", () => queueTracks([t.id], "end"), "btn-primary"),
        makeBtn("Next", "", () => queueTracks([t.id], "next")),
        makeBtn("Now", "", () => queueTracks([t.id], "now"))
      );
      row.append(info, actions);
      card.appendChild(row);
      list.appendChild(card);
    });
  }

  $("track-search-form").addEventListener("submit", (e) => {
    e.preventDefault();
    loadTracks($("track-search-input").value);
  });

  // --- yt-dlp / Playlists ---
  function updatePreviewSelectionUI() {
    const count = previewSelected.size;
    const total = previewEntries.length;
    $("dlp-preview-count").textContent = `${count} of ${total} selected`;
    [$("btn-dlp-queue-end"), $("btn-dlp-queue-next"), $("btn-dlp-queue-now")].forEach((b) => {
      b.disabled = count === 0;
    });
  }

  async function previewDLP() {
    const input = $("dlp-input").value.trim();
    if (!input) return;
    const btn = $("btn-dlp-preview");
    btn.disabled = true;
    btn.textContent = "Resolving...";
    try {
      const data = await runAction(() => api("/api/dlp/resolve", { body: { input } }));
      if (!data) return;
      previewEntries = data.entries || [];
      previewSelected = new Set(previewEntries.map((_, i) => i));
      lastCheckedIdx = null;
      const ul = $("dlp-preview-list");
      ul.innerHTML = "";
      previewEntries.forEach((entry, idx) => {
        const li = document.createElement("li");
        const label = document.createElement("label");
        label.className = "dlp-preview-item";

        const cb = document.createElement("input");
        cb.type = "checkbox";
        cb.checked = true;
        cb.dataset.idx = String(idx);
        cb.addEventListener("click", (e) => {
          const checked = cb.checked;
          if (e.shiftKey && lastCheckedIdx !== null && lastCheckedIdx !== idx) {
            const start = Math.min(lastCheckedIdx, idx);
            const end = Math.max(lastCheckedIdx, idx);
            const boxes = ul.querySelectorAll("input[type='checkbox']");
            for (let i = start; i <= end; i++) {
              if (checked) {
                previewSelected.add(i);
              } else {
                previewSelected.delete(i);
              }
              if (boxes[i]) boxes[i].checked = checked;
            }
          } else {
            if (checked) {
              previewSelected.add(idx);
            } else {
              previewSelected.delete(idx);
            }
          }
          lastCheckedIdx = idx;
          updatePreviewSelectionUI();
        });

        const num = document.createElement("span");
        num.className = "dlp-preview-index";
        num.textContent = `${idx + 1}.`;

        const text = document.createElement("span");
        text.textContent = entry.title;

        label.append(cb, num, text);
        li.appendChild(label);
        ul.appendChild(li);
      });
      $("dlp-preview-box").hidden = previewEntries.length === 0;
      updatePreviewSelectionUI();
    } finally {
      btn.disabled = false;
      btn.textContent = "Preview";
    }
  }

  function setAllPreviewSelected(selected) {
    const boxes = $("dlp-preview-list").querySelectorAll("input[type='checkbox']");
    previewSelected = new Set();
    previewEntries.forEach((_, i) => {
      if (selected) previewSelected.add(i);
      if (boxes[i]) boxes[i].checked = selected;
    });
    lastCheckedIdx = null;
    updatePreviewSelectionUI();
  }

  async function queueDLP(position, usePreview) {
    const input = $("dlp-input").value.trim();
    if (!usePreview && !input) {
      showToast("Enter a URL or search query", true);
      return;
    }
    let body;
    if (usePreview) {
      const selectedEntries = previewEntries.filter((_, i) => previewSelected.has(i));
      if (selectedEntries.length === 0) {
        showToast("Select at least one entry to queue", true);
        return;
      }
      body = { entries: selectedEntries, position };
    } else {
      body = { input, position };
    }
    const buttons = [
      $("btn-dlp-direct-end"), $("btn-dlp-direct-next"), $("btn-dlp-direct-now"),
      $("btn-dlp-queue-end"), $("btn-dlp-queue-next"), $("btn-dlp-queue-now"),
    ];
    buttons.forEach((b) => { b.disabled = true; });
    try {
      const res = await runAction(() => api("/api/dlp/queue", { body }));
      if (res) {
        const msg = res.skipped > 0
          ? `Queued ${res.queued} track(s) (${res.skipped} non-whitelisted skipped)`
          : `Queued ${res.queued} track(s)`;
        showToast(msg);
      }
    } finally {
      buttons.forEach((b) => { b.disabled = false; });
      if (previewEntries.length > 0) updatePreviewSelectionUI();
    }
  }

  $("dlp-form").addEventListener("submit", (e) => {
    e.preventDefault();
    previewDLP();
  });
  $("btn-dlp-select-all").addEventListener("click", () => setAllPreviewSelected(true));
  $("btn-dlp-select-none").addEventListener("click", () => setAllPreviewSelected(false));
  $("btn-dlp-direct-end").addEventListener("click", () => queueDLP("end", false));
  $("btn-dlp-direct-next").addEventListener("click", () => queueDLP("next", false));
  $("btn-dlp-direct-now").addEventListener("click", () => queueDLP("now", false));
  $("btn-dlp-queue-end").addEventListener("click", () => queueDLP("end", true));
  $("btn-dlp-queue-next").addEventListener("click", () => queueDLP("next", true));
  $("btn-dlp-queue-now").addEventListener("click", () => queueDLP("now", true));

  // --- Internet Radio ---
  function renderStations() {
    const grid = $("stations-grid");
    grid.innerHTML = "";
    const stations = state.stations || [];
    if (stations.length === 0) {
      const empty = document.createElement("div");
      empty.className = "empty-state";
      empty.textContent = "No radio stations configured. Add one above.";
      grid.appendChild(empty);
      return;
    }

    const activeId = state.station ? state.station.id : "";
    stations.forEach((st) => {
      const isActive = state.mode === "internet_radio" && state.playing && st.id === activeId;
      const card = document.createElement("div");
      card.className = "station-card" + (isActive ? " is-active" : "");

      const top = document.createElement("div");
      const name = document.createElement("h3");
      name.className = "station-name";
      name.textContent = st.name;

      const meta = document.createElement("div");
      meta.className = "media-card-sub";
      if (st.genre) {
        const g = document.createElement("span");
        g.textContent = st.genre;
        meta.appendChild(g);
      }
      if (st.use_ytdlp) {
        const y = document.createElement("span");
        y.className = "badge badge-accent";
        y.textContent = "yt-dlp";
        meta.appendChild(y);
      }
      if (isActive) {
        const live = document.createElement("span");
        live.className = "badge badge-live";
        live.textContent = "Live";
        meta.appendChild(live);
      }

      const urlEl = document.createElement("p");
      urlEl.className = "station-url";
      urlEl.textContent = st.url;

      top.append(name, meta, urlEl);

      const actions = document.createElement("div");
      actions.className = "station-actions";
      const playBtn = isActive
        ? makeBtn("Stop", "Stop radio stream", () => runAction(() => api("/api/player/stop", { body: {} })))
        : makeBtn("Tune In", `Play ${st.name}`, () => runAction(() => api("/api/radio/play", { body: { id: st.id } })), "btn-primary");
      const delBtn = makeBtn("Remove", `Remove ${st.name}`, () =>
        runAction(() => api("/api/radio/stations/delete", { body: { id: st.id } }), `Removed ${st.name}`),
        "btn-danger"
      );
      actions.append(playBtn, delBtn);

      card.append(top, actions);
      grid.appendChild(card);
    });
  }

  $("btn-open-add-station").addEventListener("click", () => {
    $("add-station-form").reset();
    $("add-station-dialog").showModal();
  });
  $("btn-cancel-station").addEventListener("click", () => $("add-station-dialog").close());
  $("add-station-form").addEventListener("submit", async (e) => {
    e.preventDefault();
    const res = await runAction(
      () => api("/api/radio/stations", {
        body: {
          name: $("station-name").value,
          url: $("station-url").value,
          genre: $("station-genre").value,
          use_ytdlp: $("station-ytdlp").checked,
        },
      }),
      "Station added"
    );
    if (res) $("add-station-dialog").close();
  });

  // --- SSE Connection ---
  function connectEvents() {
    const es = new EventSource("/api/events");
    es.onopen = () => {
      $("conn-badge").textContent = "Connected";
      $("conn-badge").className = "badge badge-live";
    };
    es.addEventListener("state", (e) => {
      state = JSON.parse(e.data);
      render();
    });
    es.onerror = () => {
      $("conn-badge").textContent = "Reconnecting";
      $("conn-badge").className = "badge badge-muted";
    };
  }

  api("/api/state").then((initial) => {
    state = initial;
    render();
    loadAlbums("");
  }).catch((err) => showToast(err.message, true));

  connectEvents();
})();
