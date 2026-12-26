// Intro video on the landing page: the preview above the demo box opens the
// video in a large dialog. The file is loaded only after the click.

// A phone held upright gets the portrait video, which shows the phone layout
// of the app with larger captions. Keep the query equal to the variant
// max-sm:portrait: of the player in index.html.
const INTRO_PORTRAIT_QUERY = '(max-width: 639px) and (orientation: portrait)';

function openIntroVideo() {
  const video = document.getElementById('intro-video-player');
  const portrait = window.matchMedia(INTRO_PORTRAIT_QUERY).matches;
  video.src = portrait ? '/landing/video/intro-mobile.mp4' : '/landing/video/intro.mp4';
  document.getElementById('intro-video-dialog').showModal();
  // The visitor can press play when the browser blocks the start.
  video.play().catch(() => {});
}

document.addEventListener('DOMContentLoaded', () => {
  const dialog = document.getElementById('intro-video-dialog');
  document.getElementById('intro-video-open').addEventListener('click', openIntroVideo);
  document.getElementById('intro-video-close').addEventListener('click', () => dialog.close());
  // A click on the backdrop has the dialog itself as its target.
  dialog.addEventListener('click', e => {
    if (e.target === dialog) dialog.close();
  });
  // Escape closes the dialog without a click, so stop the video here.
  dialog.addEventListener('close', () => {
    const video = document.getElementById('intro-video-player');
    video.removeAttribute('src');
    video.load();
  });
});
