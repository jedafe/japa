-- State/province-level timezones for multi-timezone countries (§86/ADR-094
-- destination-tz modeling amendment). Migration 001261 seeded country spaces
-- with capital-city primary zones; this migration refines multi-timezone
-- countries by seeding state-level zones for states/provinces that DIVERGE
-- from the capital zone. States not updated here inherit the country zone
-- through the resolution parent-chain walk (correct — they share the capital
-- zone). Resolution already prefers the closest seeded ancestor, so no code
-- change is needed. Mappings follow the IANA canonical zone for each
-- state's capital/majority population center.
--
-- Re-resolves calendar entries whose state-level refinement changes the
-- correct zone: entries point at universities/cities/states, so the same
-- recursive walk used in 001261 recomputes and corrects them.

UPDATE spaces s SET timezone = 'America/Chicago' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'US' AND s.level = 'state' AND s.geo_code IN ('AL','AR','IA','IL','KS','LA','MN','MS','MO','ND','NE','OK','SD','TN','TX','WI');
UPDATE spaces s SET timezone = 'America/Denver' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'US' AND s.level = 'state' AND s.geo_code IN ('CO','ID','MT','NM','UT','WY');
UPDATE spaces s SET timezone = 'America/Los_Angeles' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'US' AND s.level = 'state' AND s.geo_code IN ('CA','NV','OR','WA');
UPDATE spaces s SET timezone = 'America/Phoenix' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'US' AND s.level = 'state' AND s.geo_code IN ('AZ');
UPDATE spaces s SET timezone = 'America/Anchorage' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'US' AND s.level = 'state' AND s.geo_code IN ('AK');
UPDATE spaces s SET timezone = 'Pacific/Honolulu' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'US' AND s.level = 'state' AND s.geo_code IN ('HI');
UPDATE spaces s SET timezone = 'America/Winnipeg' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'CA' AND s.level = 'state' AND s.geo_code IN ('MB');
UPDATE spaces s SET timezone = 'America/Regina' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'CA' AND s.level = 'state' AND s.geo_code IN ('SK');
UPDATE spaces s SET timezone = 'America/Edmonton' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'CA' AND s.level = 'state' AND s.geo_code IN ('AB');
UPDATE spaces s SET timezone = 'America/Vancouver' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'CA' AND s.level = 'state' AND s.geo_code IN ('BC');
UPDATE spaces s SET timezone = 'America/Halifax' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'CA' AND s.level = 'state' AND s.geo_code IN ('NS','PE');
UPDATE spaces s SET timezone = 'America/Moncton' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'CA' AND s.level = 'state' AND s.geo_code IN ('NB');
UPDATE spaces s SET timezone = 'America/St_Johns' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'CA' AND s.level = 'state' AND s.geo_code IN ('NL');
UPDATE spaces s SET timezone = 'America/Yellowknife' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'CA' AND s.level = 'state' AND s.geo_code IN ('NT');
UPDATE spaces s SET timezone = 'America/Iqaluit' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'CA' AND s.level = 'state' AND s.geo_code IN ('NU');
UPDATE spaces s SET timezone = 'America/Whitehorse' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'CA' AND s.level = 'state' AND s.geo_code IN ('YT');
UPDATE spaces s SET timezone = 'Australia/Melbourne' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'AU' AND s.level = 'state' AND s.geo_code IN ('VIC');
UPDATE spaces s SET timezone = 'Australia/Hobart' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'AU' AND s.level = 'state' AND s.geo_code IN ('TAS');
UPDATE spaces s SET timezone = 'Australia/Brisbane' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'AU' AND s.level = 'state' AND s.geo_code IN ('QLD');
UPDATE spaces s SET timezone = 'Australia/Adelaide' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'AU' AND s.level = 'state' AND s.geo_code IN ('SA');
UPDATE spaces s SET timezone = 'Australia/Perth' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'AU' AND s.level = 'state' AND s.geo_code IN ('WA');
UPDATE spaces s SET timezone = 'Australia/Darwin' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'AU' AND s.level = 'state' AND s.geo_code IN ('NT');
UPDATE spaces s SET timezone = 'America/Belem' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'BR' AND s.level = 'state' AND s.geo_code IN ('PA','AP');
UPDATE spaces s SET timezone = 'America/Manaus' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'BR' AND s.level = 'state' AND s.geo_code IN ('AM');
UPDATE spaces s SET timezone = 'America/Rio_Branco' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'BR' AND s.level = 'state' AND s.geo_code IN ('AC');
UPDATE spaces s SET timezone = 'America/Porto_Velho' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'BR' AND s.level = 'state' AND s.geo_code IN ('RO');
UPDATE spaces s SET timezone = 'America/Boa_Vista' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'BR' AND s.level = 'state' AND s.geo_code IN ('RR');
UPDATE spaces s SET timezone = 'America/Cuiaba' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'BR' AND s.level = 'state' AND s.geo_code IN ('MT');
UPDATE spaces s SET timezone = 'America/Campo_Grande' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'BR' AND s.level = 'state' AND s.geo_code IN ('MS');
UPDATE spaces s SET timezone = 'America/Tijuana' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'MX' AND s.level = 'state' AND s.geo_code IN ('BCN');
UPDATE spaces s SET timezone = 'America/Mazatlan' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'MX' AND s.level = 'state' AND s.geo_code IN ('BCS','SIN');
UPDATE spaces s SET timezone = 'America/Bahia_Banderas' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'MX' AND s.level = 'state' AND s.geo_code IN ('NAY');
UPDATE spaces s SET timezone = 'America/Cancun' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'MX' AND s.level = 'state' AND s.geo_code IN ('ROO');
UPDATE spaces s SET timezone = 'America/Hermosillo' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'MX' AND s.level = 'state' AND s.geo_code IN ('SON');
UPDATE spaces s SET timezone = 'America/Chihuahua' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'MX' AND s.level = 'state' AND s.geo_code IN ('CHH');
UPDATE spaces s SET timezone = 'Asia/Makassar' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'ID' AND s.level = 'state' AND s.geo_code IN ('BA','NB','NT','NU','SN','SA','SG','ST','KI','KS','KU');
UPDATE spaces s SET timezone = 'Asia/Jayapura' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'ID' AND s.level = 'state' AND s.geo_code IN ('PD','PT','PS','PE','PB','PA');
UPDATE spaces s SET timezone = 'Atlantic/Azores' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'PT' AND s.level = 'state' AND s.geo_code IN ('20');
UPDATE spaces s SET timezone = 'Atlantic/Canary' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'ES' AND s.level = 'state' AND s.geo_code IN ('CN');
UPDATE spaces s SET timezone = 'Asia/Jayapura' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'ID' AND s.level = 'state' AND s.timezone IS NULL AND s.name ILIKE '%maluku%';
UPDATE spaces s SET timezone = 'Asia/Makassar' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'ID' AND s.level = 'state' AND s.timezone IS NULL AND s.name ILIKE '%gorontalo%';
UPDATE spaces s SET timezone = 'Asia/Makassar' FROM spaces p WHERE s.parent_id = p.id AND p.geo_code = 'ID' AND s.level = 'state' AND s.timezone IS NULL AND s.name ILIKE '%sulawesi barat%';

-- Re-resolve entry timezones now that state-level zones exist: walk up the
-- parent chain and take the FIRST non-null timezone (closest ancestor wins).
WITH RECURSIVE walk AS (
  SELECT s.id AS leaf, s.id, s.parent_id, s.timezone, 0 AS depth
  FROM spaces s
  WHERE s.id IN (SELECT DISTINCT destination_space_id FROM calendar_entries WHERE deleted_at IS NULL)
  UNION ALL
  SELECT w.leaf, s.id, s.parent_id, s.timezone, w.depth + 1
  FROM walk w JOIN spaces s ON s.id = w.parent_id
  WHERE w.timezone IS NULL AND w.depth < 6
), resolved AS (
  SELECT DISTINCT ON (leaf) leaf, timezone
  FROM walk WHERE timezone IS NOT NULL AND timezone <> ''
  ORDER BY leaf, depth
)
UPDATE calendar_entries e SET timezone = r.timezone
FROM resolved r
WHERE e.destination_space_id = r.leaf AND e.deleted_at IS NULL AND e.timezone IS DISTINCT FROM r.timezone;
