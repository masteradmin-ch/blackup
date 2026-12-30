// A film starts by itself, without sound, when most of it is in sight, one at a time. It never does so
// when the reader wants less motion or saves data, inside [data-films="ask"], or once the reader has
// used it or it has reached its end.

const quiet = matchMedia('(prefers-reduced-motion: reduce)');
const saving = (navigator as { connection?: { saveData?: boolean } }).connection?.saveData === true;

const films = [...document.querySelectorAll<HTMLVideoElement>('.film video')];
const own = films.filter((film) => !film.closest('[data-films="ask"]'));
const share = new Map<HTMLVideoElement, number>();
const done = new WeakSet<HTMLVideoElement>();
/** The film that this script started. */
let playing: HTMLVideoElement | undefined;

function stop() {
  const film = playing;
  playing = undefined; // first, so that the event "pause" is not taken for the reader's
  film?.pause();
}

function choose() {
  if (quiet.matches || saving || document.hidden) return stop();
  if (playing && (share.get(playing) ?? 0) >= 0.6) return;
  stop();
  if (films.some((film) => !film.paused)) return; // the reader is watching one
  const next = own.find((film) => !done.has(film) && (share.get(film) ?? 0) >= 0.6);
  if (!next) return;
  playing = next;
  next.muted = true;
  next.play().catch(() => {
    // the browser does not want it: the controls are there
    if (playing === next) playing = undefined;
    done.add(next);
  });
}

/** Puts a button on the still picture, which the browser's own controls would half cover. */
function cover(film: HTMLVideoElement) {
  const frame = document.createElement('div');
  frame.className = 'film-frame';
  const button = document.createElement('button');
  button.type = 'button';
  button.className = 'film-play';
  button.setAttribute('aria-label', `${document.documentElement.lang === 'de' ? 'Film abspielen' : 'Play the film'}: ${film.getAttribute('aria-label')}`);
  film.replaceWith(frame);
  film.controls = false;
  frame.append(film, button);
  button.addEventListener('click', () => {
    film.play().catch(() => (film.controls = true));
    film.focus();
  });
  film.addEventListener('play', () => {
    film.controls = true;
    button.remove();
  }, { once: true });
}

for (const film of films) {
  cover(film);
  film.addEventListener('ended', () => {
    done.add(film);
    if (playing === film) playing = undefined;
    choose();
  });
  film.addEventListener('pause', () => {
    if (playing !== film || film.ended) return;
    done.add(film);
    playing = undefined;
  });
  film.addEventListener('play', () => {
    if (playing === film) return;
    // started by the reader
    done.add(film);
    stop();
    for (const other of films) if (other !== film) other.pause();
  });
}

const observer = new IntersectionObserver(
  (entries) => {
    for (const entry of entries) share.set(entry.target as HTMLVideoElement, entry.intersectionRatio);
    choose();
  },
  { threshold: [0, 0.6] },
);
for (const film of own) observer.observe(film);
quiet.addEventListener('change', choose);
document.addEventListener('visibilitychange', choose);
