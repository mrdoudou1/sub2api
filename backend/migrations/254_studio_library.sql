ALTER TABLE studio_generations ADD COLUMN IF NOT EXISTS favorite boolean NOT NULL DEFAULT false;
ALTER TABLE studio_generations ADD COLUMN IF NOT EXISTS category varchar(60) NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS studio_user_category_idx ON studio_generations(user_id, category);
