import { pb } from '@src/lib/api/pocketbase/pocketbase.ts';

import type { User } from '@src/types/auth.ts';
import type { Activity, Attachment, Lodging, Transportation, TravellerProfile, Trip } from '@src/types/trips.ts';

/** A record whose file field is protected: its files are only served with a file token. */
export type ProtectedFileRecord = Trip | Transportation | Lodging | Activity | Attachment | TravellerProfile;

export type FileUrlOptions = { thumb?: string; download?: boolean };

// PocketBase file tokens are valid for three minutes by default. Reusing one
// for a minute saves a request per image when a page shows many files.
const TOKEN_REUSE_MS = 60 * 1000;

// The token request is a POST, which the service worker passes straight to the
// network. On a connection that hangs, give up as soon as the service worker
// would fall back to its cache for the file itself.
const TOKEN_TIMEOUT_MS = 3 * 1000;

let cachedToken: { authToken: string; token: Promise<string>; until: number } | undefined;

/** Returns a short-lived token that lets the signed-in user download protected files. */
export const getFileToken = (): Promise<string> => {
  const now = Date.now();
  const authToken = pb.authStore.token;
  if (cachedToken && cachedToken.authToken === authToken && cachedToken.until > now) {
    return cachedToken.token;
  }

  if (typeof navigator !== 'undefined' && navigator.onLine === false) {
    return Promise.reject(new Error('offline'));
  }

  const token = pb.files.getToken({ signal: AbortSignal.timeout(TOKEN_TIMEOUT_MS) });
  const entry = { authToken, token, until: now + TOKEN_REUSE_MS };
  cachedToken = entry;
  token.catch(() => {
    if (cachedToken === entry) {
      cachedToken = undefined;
    }
  });
  return token;
};

/**
 * Builds the URL of a protected file, with a file token for the signed-in user.
 *
 * Without a connection no token can be requested, so the URL is returned
 * without one: files of trips saved on the device are kept under their URL
 * without the token (see offline/sync.ts), and the service worker serves that
 * copy whether or not a token is given. Online, such a URL is refused.
 */
export const getProtectedFileUrl = async (
  record: ProtectedFileRecord,
  fileName: string,
  options: FileUrlOptions = {}
): Promise<string> => {
  let token = '';
  try {
    token = await getFileToken();
  } catch {
    // offline, or signed out
  }
  return pb.files.getURL(record, fileName, token ? { ...options, token } : options);
};

/** Opens a protected file in a new tab. */
export const openProtectedFile = async (record: ProtectedFileRecord, fileName: string) => {
  // Open the tab while still handling the click, so it isn't blocked as a
  // pop-up, and point it at the file once the token arrives.
  const tab = window.open('', '_blank');
  const url = await getProtectedFileUrl(record, fileName);
  if (tab) {
    tab.opener = null;
    tab.location.href = url;
  } else {
    window.open(url, '_blank', 'noopener');
  }
};

/** Downloads a protected file under the given name. */
export const downloadProtectedFile = async (record: ProtectedFileRecord, fileName: string, saveAs: string) => {
  // The download attribute is enough for a file on the same origin. Leaving
  // out ?download keeps the URL the one the service worker cached offline.
  const url = await getProtectedFileUrl(record, fileName);
  const link = document.createElement('a');
  link.href = url;
  link.download = saveAs;
  document.body.appendChild(link);
  link.click();
  link.remove();
};

/** Avatars are not protected: collaborators see each other's avatars. */
export const getAvatarUrl = (user: User, fileName: string) => {
  return pb.files.getURL(user, fileName);
};
