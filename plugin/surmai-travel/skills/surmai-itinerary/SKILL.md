---
name: surmai-itinerary
description: Create Surmai trips, edit trip details, and directly manage activities, lodging, and transportation, or prepare optional reviewable proposals.
---

Use `create_trip` when the user requests a new trip. Its `fields` require `name`, `start_date`, and `end_date` (YYYY-MM-DD local calendar dates, end date inclusive). Optional fields are `description`, `notes`, `destinations`, and `budget` ({value, currency}). The server sets ownership to the linked user. Ask one concise question when required details are missing. After an uncertain create result, list trips before retrying to avoid duplicates.

Use `list_trips` and `get_trip_itinerary` to establish current trip and record IDs before edits. For `update_trip`, pass `trip_id`, the returned `trip_revision` as `expected_revision`, and only changed `fields`. Fields match create_trip. Omitted fields preserve saved values; empty description/notes clears text, an empty destinations list clears destinations, and a zero budget sets the amount to zero. Destination objects use name, id, stateName, countryName, latitude, longitude, and timezone (IANA name). Merge the complete saved destination list before replacing it. Never invent coordinates, reservation codes, addresses, or flight times. Ownership, collaborators, traveller profiles, expenses and attachments cannot be changed through these tools.

For requested itinerary edits, use `update_itinerary` with `trip_id`, the fresh `itinerary_revision` as `expected_revision`, and 1 to 25 changes. It saves the entire batch atomically and returns `applied: true` only after success. Confirm deletions with the user before setting `confirm_deletions: true`. Preserve unrelated fields. If a revision is stale, read again and reconcile the requested edits; never silently overwrite newer changes.

When the user requests a preview or review before saving, use `propose_itinerary_changes` instead. This optional workflow creates a proposal and requires approval inside Surmai. All write tools require `surmai:write` in addition to read permission. If write access is missing, explain that the connection must be reauthorized; never ask for credentials in chat.

Each change needs `operation` (create, update, or delete) and `entity_type` (activity, lodging, or transportation). Creates omit `record_id`; updates and deletes use IDs returned by Surmai. Combine edits to the same record into one change. Only propose deletes explicitly requested by the user.

Supported fields:

| Entity | Fields |
| --- | --- |
| Activity | name, description, address, start_time, end_time, link, metadata |
| Lodging | name, type, address, start_time, end_time, confirmation, link, metadata |
| Transportation | type, origin, destination, departure_time, arrival_time, notes, link, metadata |

An activity create requires name and start_time. A lodging create requires name, type, address, start_time, and end_time. A transportation create requires type, origin, destination, departure_time, and arrival_time. Use supported Surmai types observed in existing records, and RFC3339 times with the event's local timezone offset. The backend preserves local wall-clock time for Surmai storage.

Use `clear` only for explicitly requested supported scalar fields; null field values preserve existing values. Metadata must be a nonempty object and replaces the complete metadata object, so merge existing metadata before changing it. Do not put trip IDs, ownership, expenses, participants, or attachment references inside fields. Cost edits and attachment uploads are not supported.

After direct writes, link the returned `url` and summarize saved changes. For proposals, show the preview and clickable `review_url`, and tell the user to approve or reject it in the trip's Assistant tab. Never say a pending proposal was applied. Use `get_proposal` to verify proposal status when asked. No second AI assistant is needed.

If the trip or a target changed after preview, approval rejects the stale proposal. Read the trip again and create a fresh proposal that reflects the user's requested result. Do not retry stale IDs or silently overwrite changes.
