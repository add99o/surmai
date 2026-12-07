import { useEffect, useState } from 'react';

import { getProtectedFileUrl } from '@src/lib/api';

import type { FileUrlOptions, ProtectedFileRecord } from '@src/lib/api/pocketbase/files.ts';

/**
 * The URL of a protected file, with a file token for the signed-in user.
 * It is undefined until the token arrives, or when there is no file.
 */
export const useProtectedFileUrl = (
  record: ProtectedFileRecord,
  fileName: string | undefined,
  options: FileUrlOptions = {}
): string | undefined => {
  const [url, setUrl] = useState<{ key: string; url: string }>();
  const { thumb, download } = options;
  const key = fileName ? [record.id, fileName, thumb, download].join('/') : '';

  useEffect(() => {
    if (!fileName) {
      return;
    }
    let current = true;
    getProtectedFileUrl(record, fileName, { thumb, download }).then((fileUrl) => {
      if (current) {
        setUrl({ key, url: fileUrl });
      }
    });
    return () => {
      current = false;
    };
    // the key covers the record and file that the URL is built from
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key]);

  // a URL for a previous file is never returned
  return url && url.key === key ? url.url : undefined;
};
