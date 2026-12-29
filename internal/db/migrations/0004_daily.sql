-- Daily totals read a range of days, so the rows they sum need an index on time.
CREATE INDEX redemptions_at_idx ON redemptions (at);
CREATE INDEX payouts_at_idx ON payouts (at);
CREATE INDEX events_name_closed_at_idx ON events (name, closed_at);
DROP INDEX events_name_idx; -- covered by the index above
