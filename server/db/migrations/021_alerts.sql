-- Alerts: the platform's five alerts, which portal-api starts and ends from
-- the status of the platform's resource, read every 60 seconds, and which
-- admins see in the bell and are mailed (spec/portal/operations.md, Alerts).
--
-- An alert is its kind, what it is about — a part's name, a disk's first
-- volume, certificate, backups or update — when it started and when it ended.
-- One alert of a kind is active for one subject: the partial unique index
-- below is what makes two portal-apis that check at once start one, not two.
-- While it is active its title, its text and the values that filled them in
-- are written again at each check; once it has ended it keeps its last, and
-- the sentence of its end.
--
-- memo is what the rules keep from one check to the next: the setting a
-- part's alert started with, the volumes of a disk, a failed self-check. mail
-- is what became of its mails, after each address, until its end mail is
-- done, and then their numbers; mail_due is when its mail has work next,
-- mailed_at when the mail server first took its start mail.
--
-- An alert is kept until 90 days after it ended, swept every hour. alert_seen
-- says which admin has seen which, and when: an alert is seen by an admin
-- who saw it since it last changed, when it started or when it ended.
--
-- Idempotent: applied on every boot.

CREATE TABLE IF NOT EXISTS alerts (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  kind       text NOT NULL CHECK (kind IN ('part-not-ready', 'volume-full', 'certificate-ends', 'no-good-backup', 'update-failed')),
  about      text NOT NULL CHECK (about <> '' AND char_length(about) <= 253),
  title      text NOT NULL CHECK (title <> '' AND char_length(title) <= 80),
  text       text NOT NULL CHECK (text <> '' AND char_length(text) <= 280),
  vals       jsonb NOT NULL DEFAULT '{}',
  end_text   text NOT NULL DEFAULT '' CHECK (char_length(end_text) <= 280),
  end_vals   jsonb NOT NULL DEFAULT '{}',
  memo       jsonb NOT NULL DEFAULT '{}',
  mail       jsonb NOT NULL DEFAULT '{}',
  mail_due   timestamptz,
  mailed_at  timestamptz,
  started_at timestamptz NOT NULL,
  ended_at   timestamptz
);

-- One active alert of a kind for one subject.
CREATE UNIQUE INDEX IF NOT EXISTS alerts_active ON alerts (kind, about) WHERE ended_at IS NULL;
-- The list, and the sweep.
CREATE INDEX IF NOT EXISTS alerts_ended ON alerts (ended_at);
-- The mails that have work.
CREATE INDEX IF NOT EXISTS alerts_mail_due ON alerts (mail_due) WHERE mail_due IS NOT NULL;
-- Whether a start of the same alert was mailed in the last 24 hours.
CREATE INDEX IF NOT EXISTS alerts_mailed ON alerts (kind, about, mailed_at) WHERE mailed_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS alert_seen (
  alert_id uuid NOT NULL REFERENCES alerts(id) ON DELETE CASCADE,
  sub      text NOT NULL CHECK (sub <> '' AND length(sub) <= 255),
  seen_at  timestamptz NOT NULL,
  PRIMARY KEY (alert_id, sub)
);

CREATE INDEX IF NOT EXISTS alert_seen_sub ON alert_seen (sub);
