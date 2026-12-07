import { pb } from '@src/lib/api/pocketbase/pocketbase.ts';

import type { Invitation } from '@src/types/invitations.ts';

export const sendCollaborationInvitation = (email: string, message: string, tripId: string): Promise<Invitation> => {
  return pb.collection('invitations').create({
    recipientEmail: email.toLowerCase(),
    message,
    trip: tripId,
  });
};

export const listInvitations = (): Promise<Invitation[]> => {
  return pb
    .collection('invitations')
    .getList(1, 50, {
      // expired invitations stay open until the hourly cleanup job runs, but can no longer be answered
      filter: `status="open" && (expiresOn = "" || expiresOn > @now)`,
      sort: '-created',
    })
    .then((result) => result.items as unknown as Invitation[]);
};

export const invitationAction = ({ invitationId, accept }: { invitationId: string; accept: boolean }) => {
  return pb.collection('invitations').update(invitationId, {
    status: accept ? 'accepted' : 'rejected',
  });
};
