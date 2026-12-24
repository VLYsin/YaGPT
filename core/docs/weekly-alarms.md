# Weekly alarm recurrence
The existing `repeat` string is extended without changing the state-file shape:
`daily`, `weekdays` (Mon–Fri), `weekends` (Sat+Sun), or `weekly:mon,wed,fri`.
Custom weekday IDs are English lowercase, unique, in ISO Monday–Sunday order.
Omit repeat for a single alarm. A recurring alarm must specify an IANA zone;
its initial future due_at must land on an enabled local day. A timer never repeats.
The next occurrence preserves the original wall clock, not the snoozed time.
Spring-gap times are skipped, fall overlaps ring once at the earlier matching instant.
On ACK, missed subsequent occurrences are not replayed. A failed storage write does
not advance the schedule. The station receives ordinary UTC due times with occurrence
identifiers; it need not interpret the recurrence syntax. A restart does not create
extra records or replay an already acknowledged occurrence.
