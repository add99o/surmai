import { Button, Container, Group, Space } from '@mantine/core';
import { IconDownload } from '@tabler/icons-react';

import { HtmlViewer } from '@src/components/trip/attachments/HtmlViewer.tsx';
import { ImageViewer } from '@src/components/trip/attachments/ImageViewer.tsx';
import { PDFViewer } from '@src/components/trip/attachments/PDFViewer.tsx';
import { downloadProtectedFile } from '@src/lib/api';
import { useProtectedFileUrl } from '@src/lib/hooks/useProtectedFileUrl.ts';

import type { ContextModalProps } from '@mantine/modals';
import type { Attachment } from '@src/types/trips.ts';

export const AttachmentViewer = ({
  innerProps,
}: ContextModalProps<{
  attachment: Attachment;
}>) => {
  const { attachment } = innerProps;
  const fileName = attachment.name;
  const attachmentUrl = useProtectedFileUrl(attachment, attachment.file);

  const extension = fileName.split('.').pop()?.toLowerCase();
  const isPdf = extension === 'pdf';
  const isImage = extension && ['jpg', 'jpeg', 'png', 'webp', 'bmp'].includes(extension);
  const isHtml = extension && ['html', 'htm'].includes(extension);
  return (
    <Container>
      <Group>
        <Button
          w={'auto'}
          // the file token in the viewer's URL may have expired by now
          onClick={() => downloadProtectedFile(attachment, attachment.file, fileName)}
          rightSection={<IconDownload size={14} />}
        >
          Download
        </Button>
      </Group>
      <Space h="md" />
      <Group>
        {' '}
        {attachmentUrl && isPdf && <PDFViewer documentUrl={attachmentUrl} />}
        {attachmentUrl && isImage && <ImageViewer imageUrl={attachmentUrl} imageName={fileName} />}
        {attachmentUrl && isHtml && <HtmlViewer url={attachmentUrl} />}
        {!(isPdf || isImage) && <div> Unable to render this file</div>}
      </Group>
    </Container>
  );
};
