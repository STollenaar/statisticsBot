-- summary_invocations records that an attempt failed but not why.
--
-- The cause was logged and then dropped: the admin view and its JSON export
-- showed status "failed" with nothing else, so diagnosing one meant correlating
-- against pod logs by timestamp, and after a restart meant not diagnosing it at
-- all. raw_response only helps for the one failure mode where the model replied
-- with something unparseable; a transport error, an auth rejection or an empty
-- choices array leaves it blank.
ALTER TABLE summary_invocations ADD COLUMN IF NOT EXISTS error VARCHAR;
