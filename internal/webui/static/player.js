"use strict";

// updatePlaybackTime reads the media clock used by word highlighting and bookmark jumps.
function updatePlaybackTime() {
  const audio = $("audio-player");
  const seek = $("play-seek");
  const duration = Number.isFinite(audio.duration) ? audio.duration : state.meeting?.duration || 0;
  const position = audio.currentTime || 0;
  seek.disabled = !duration || !audio.readyState;
  seek.max = duration;
  seek.value = position;
  seek.style.setProperty("--played", (duration ? Math.min(100, 100 * position / duration) : 0) + "%");
  $("play-position").textContent = formatClock(position);
  $("play-length").textContent = formatClock(duration);
  seek.setAttribute("aria-valuetext", formatClock(position) + " / " + formatClock(duration));
}

// updatePlayButton handles playback initiated from the transcript as well as the transport.
function updatePlayButton() {
  const audio = $("audio-player");
  const button = $("play-toggle");
  const playing = !audio.paused && !audio.ended;
  button.classList.toggle("playing", playing);
  button.title = playing ? "暂停播放" : "播放";
  button.setAttribute("aria-label", button.title);
}

// updatePlayerVolume keeps muted audio distinct from its last non-zero volume.
function updatePlayerVolume() {
  const audio = $("audio-player");
  const muted = audio.muted || audio.volume === 0;
  $("play-level").value = audio.muted ? 0 : Math.round(audio.volume * 100);
  $("play-mute").textContent = muted ? "取消静音" : "静音";
  $("play-volume").classList.toggle("muted", muted);
}

// wirePlayer uses native range and select controls so keyboard, touch and assistive technology keep working.
function wirePlayer() {
  const audio = $("audio-player");
  $("play-toggle").onclick = () => {
    if (!audio.paused) return audio.pause();
    audio.play().catch(error => {
      if (error.name !== "AbortError") notify("无法播放录音，请检查音频文件。");
    });
  };
  $("play-seek").oninput = event => {
    audio.currentTime = event.target.valueAsNumber;
    updatePlaybackTime();
  };
  $("play-rate").onchange = event => {
    audio.defaultPlaybackRate = audio.playbackRate = Number(event.target.value);
  };
  $("play-level").oninput = event => {
    audio.muted = false;
    audio.volume = event.target.valueAsNumber / 100;
  };
  $("play-mute").onclick = () => {
    audio.muted = !audio.muted && audio.volume > 0;
    if (!audio.volume) audio.volume = 1;
  };
  audio.addEventListener("volumechange", updatePlayerVolume);
  for (const event of ["play", "pause", "ended", "emptied"]) audio.addEventListener(event, updatePlayButton);
  for (const event of ["loadedmetadata", "durationchange", "timeupdate", "seeking", "emptied"]) {
    audio.addEventListener(event, updatePlaybackTime);
  }
  updatePlayerVolume();
}
