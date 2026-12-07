import dayjs from 'dayjs';

import { listActivities } from '@src/lib/api/pocketbase/activities.ts';
import { getTripAttachments } from '@src/lib/api/pocketbase/attachments.ts';
import { getProtectedFileUrl } from '@src/lib/api/pocketbase/files.ts';
import { listLodgings } from '@src/lib/api/pocketbase/lodgings.ts';
import { pb } from '@src/lib/api/pocketbase/pocketbase.ts';
import { listTransportations } from '@src/lib/api/pocketbase/transportations.ts';
import { startDateInYearFilter } from '@src/lib/time.ts';

import type { ProtectedFileRecord } from '@src/lib/api/pocketbase/files.ts';
import type { User } from '@src/types/auth.ts';
import type { Activity, Collaborator, Lodging, NewTrip, Transportation, Trip } from '@src/types/trips.ts';

const trips = pb.collection('trips');

export const createTrip = async (data: NewTrip) => {
  return (await trips.create(data)) as Trip;
};

export const getTrip = (tripId: string): Promise<Trip> => {
  return trips.getOne<Trip>(tripId);
};

export const listUpcomingTrips = async (): Promise<Trip[]> => {
  const threshold = dayjs().format('YYYY-MM-DD');
  return trips.getFullList<Trip>({
    sort: 'startDate',
    filter: `endDate >= "${threshold}"`,
  });
};

export const listPastTrips = async (): Promise<Trip[]> => {
  const threshold = dayjs().format('YYYY-MM-DD');
  return trips.getFullList<Trip>({
    sort: '-endDate',
    filter: `endDate < "${threshold}"`,
  });
};

export const listAllTrips = async (): Promise<Trip[]> => {
  return trips.getFullList<Trip>({
    sort: '-startDate',
  });
};

export const listTripsByYear = async (year: string): Promise<Trip[]> => {
  const filter = startDateInYearFilter('startDate', year);
  return trips.getFullList<Trip>({
    sort: '-startDate',
    filter,
  });
};

export const listCollaborators = ({ tripId }: { tripId: string }): Promise<User[]> => {
  return pb.send(`/api/surmai/trip/${tripId}/collaborators`, {
    method: 'GET',
  });
};

export const updateTrip = (tripId: string, data: Trip) => {
  return trips.update(tripId, data);
};

export const deleteTrip = (tripId: string) => {
  return trips.delete(tripId);
};

export const uploadTripCoverImage = (tripId: string, coverImage: File | Blob) => {
  const formData = new FormData();
  formData.append('coverImage', coverImage);
  return trips.update(tripId, formData);
};

export const addCollaborators = (tripId: string, userIds: string[]): Promise<Collaborator> => {
  return trips.update(tripId, {
    'collaborators+': userIds,
  });
};

export const deleteCollaborator = (tripId: string, userId: string): Promise<Collaborator> => {
  return trips.update(tripId, {
    'collaborators-': userId,
  });
};

export const saveTripNotes = (tripId: string, notes: string): Promise<Trip> => {
  return trips.update(tripId, {
    notes: notes,
  });
};

// Downloads the trip's files so that the service worker caches them for offline use.
const prefetchFiles = (files: { record: ProtectedFileRecord; fileName: string }[]) => {
  files.forEach(({ record, fileName }) => {
    getProtectedFileUrl(record, fileName)
      .then((url) => fetch(url))
      .then(() => {
        console.log('Attachment ', fileName, ' downloaded');
      })
      .catch((error) => {
        console.warn('Attachment ', fileName, ' could not be downloaded', error);
      });
  });
};

const legacyAttachments = (records: (Transportation | Lodging | Activity)[]) =>
  records.flatMap((record) => (record.attachments || []).map((fileName) => ({ record, fileName })));

export const loadEverything = (tripId: string) => {
  return getTrip(tripId)
    .then(() => {
      return getTripAttachments(tripId);
    })
    .then((attachments) => {
      prefetchFiles(attachments.map((attachment) => ({ record: attachment, fileName: attachment.file })));
    })
    .then(() => {
      return listTransportations(tripId);
    })
    .then((transportations) => {
      prefetchFiles(legacyAttachments(transportations));
    })
    .then(() => {
      return listLodgings(tripId);
    })
    .then((lodgings) => {
      prefetchFiles(legacyAttachments(lodgings));
    })
    .then(() => {
      return listActivities(tripId);
    })
    .then((activities) => {
      prefetchFiles(legacyAttachments(activities));
    });
};

export const exportTripData = async (tripId: string) => {
  return pb
    .send(`/api/surmai/trip/${tripId}/export`, {
      method: 'POST',
    })
    .then((response) => {
      return Uint8Array.from(atob(response.data), (c) => c.charCodeAt(0));
    });
};

export const importTripData = async (file: File) => {
  const formData = new FormData();
  formData.append('tripData', file);
  return await pb.send(`/api/surmai/trip/import`, {
    method: 'POST',
    body: formData,
  });
};

export const exportCalendar = ({ tripId }: { tripId: string }) => {
  return pb
    .send(`/api/surmai/trip/${tripId}/calendar`, {
      method: 'POST',
    })
    .then((response) => {
      return response;
    });
};
