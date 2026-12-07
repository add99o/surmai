import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

import { createMockPocketBase } from '@tests/unit/helpers/pocketbase';

const client = createMockPocketBase();
vi.mock('@src/lib/api/pocketbase/pocketbase', () => ({
  pb: client.pb,
  pbAdmin: client.pbAdmin,
  pocketBaseUrl: 'http://localhost',
  pocketBaseClients: { user: client.pb, admin: client.pbAdmin },
}));

const api = await import('@src/lib/api/pocketbase/files');

const attachment = { id: 'a1', name: 'ticket.pdf', file: 'ticket_abc.pdf' };
const { getToken, getURL } = client.pb.files;

let session = 0;
beforeEach(() => {
  // a new sign-in for each test, so no test reuses another's token
  session += 1;
  client.pb.authStore.token = `auth-${session}`;
  getToken.mockReset().mockResolvedValue(`file-token-${session}`);
  getURL.mockClear();
});

afterEach(() => vi.useRealTimers());

describe('getProtectedFileUrl', () => {
  it('adds a file token for the signed-in user', async () => {
    await api.getProtectedFileUrl(attachment, attachment.file, { thumb: '300x125' });

    expect(getURL).toHaveBeenCalledWith(attachment, 'ticket_abc.pdf', {
      thumb: '300x125',
      token: `file-token-${session}`,
    });
  });

  it('reuses a token for a minute', async () => {
    vi.useFakeTimers();
    await api.getProtectedFileUrl(attachment, attachment.file);
    vi.advanceTimersByTime(59 * 1000);
    await api.getProtectedFileUrl(attachment, attachment.file);
    expect(getToken).toHaveBeenCalledTimes(1);

    vi.advanceTimersByTime(2 * 1000);
    await api.getProtectedFileUrl(attachment, attachment.file);
    expect(getToken).toHaveBeenCalledTimes(2);
  });

  it("doesn't reuse another user's token", async () => {
    await api.getProtectedFileUrl(attachment, attachment.file);
    client.pb.authStore.token = 'someone-else';
    await api.getProtectedFileUrl(attachment, attachment.file);

    expect(getToken).toHaveBeenCalledTimes(2);
  });

  it('leaves the token out when none can be had, so the offline copy is used', async () => {
    getToken.mockRejectedValue(new TypeError('Failed to fetch'));

    await api.getProtectedFileUrl(attachment, attachment.file, { download: true });
    expect(getURL).toHaveBeenCalledWith(attachment, 'ticket_abc.pdf', { download: true });

    // a failed request isn't reused once the connection is back
    getToken.mockResolvedValue('fresh-token');
    await api.getProtectedFileUrl(attachment, attachment.file);
    expect(getURL).toHaveBeenLastCalledWith(attachment, 'ticket_abc.pdf', { token: 'fresh-token' });
  });
});

describe('getFileToken', () => {
  it("doesn't wait on the network when the device is offline", async () => {
    const onLine = vi.spyOn(navigator, 'onLine', 'get').mockReturnValue(false);
    try {
      await api.getProtectedFileUrl(attachment, attachment.file);
    } finally {
      onLine.mockRestore();
    }

    expect(getToken).not.toHaveBeenCalled();
    expect(getURL).toHaveBeenCalledWith(attachment, 'ticket_abc.pdf', {});
  });

  it('gives up on a token request that hangs', async () => {
    await api.getFileToken();

    const [options] = getToken.mock.calls[0] as unknown as [{ signal: AbortSignal }];
    expect(options.signal).toBeInstanceOf(AbortSignal);
  });
});

describe('getAvatarUrl', () => {
  it('builds a public URL without a token', () => {
    const user = { id: 'u1', avatar: 'me.png' };
    api.getAvatarUrl(user as never, 'me.png');

    expect(getURL).toHaveBeenCalledWith(user, 'me.png');
    expect(getToken).not.toHaveBeenCalled();
  });
});
