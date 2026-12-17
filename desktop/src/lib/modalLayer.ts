type TopDialogListener = (topDialog: HTMLDialogElement | null) => void;

const openDialogs: HTMLDialogElement[] = [];
const listeners = new Set<TopDialogListener>();

function emitTopDialog() {
  const top = getTopOpenDialog();
  listeners.forEach((fn) => fn(top));
}

export function getTopOpenDialog(): HTMLDialogElement | null {
  for (let i = openDialogs.length - 1; i >= 0; i--) {
    const el = openDialogs[i];
    if (el && el.isConnected && el.open) {
      return el;
    }
    openDialogs.splice(i, 1);
  }
  return null;
}

export function registerOpenDialog(el: HTMLDialogElement): void {
  const idx = openDialogs.indexOf(el);
  if (idx !== -1) openDialogs.splice(idx, 1);
  openDialogs.push(el);
  emitTopDialog();
}

export function unregisterOpenDialog(el: HTMLDialogElement): void {
  const idx = openDialogs.indexOf(el);
  if (idx !== -1) {
    openDialogs.splice(idx, 1);
    emitTopDialog();
  }
}

export function subscribeTopDialog(fn: TopDialogListener): () => void {
  listeners.add(fn);
  return () => {
    listeners.delete(fn);
  };
}
