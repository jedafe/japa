-- §80 Guide Relevance Matching — verification fixture set.
-- Seeds a materialized /wiki/canada/settling-in article (category settling_in,
-- which aliases to the relocation guide category) plus four Canada-targeted
-- guides arranged so the boost is observable: the two relocation guides carry
-- tiny view counts while the banking guides carry high ones, so popular
-- ordering puts banking first but wiki_category=settling_in ordering must
-- surface the relocation pair ahead of them. Idempotent by slug cleanup.
-- Ref: japaconnect-engineering/sections/80-destination-wiki.md

DELETE FROM wiki_revisions WHERE summary='Seed: settling-in essentials';
DELETE FROM contents WHERE slug IN ('settling-in-first-90-days-canada','settling-in-winter-survival-canada','banking-newcomer-accounts-canada','banking-credit-score-canada-guide');

INSERT INTO wiki_revisions (wiki_page_id, content, summary, status, submitted_by, reviewed_by, reviewed_at, ai_generated, content_hash, kind)
SELECT w.id, '{"type": "doc", "content": [{"type": "paragraph", "content": [{"type": "text", "text": "Settling in Canada involves more than arriving \u2014 the first months determine how quickly a newcomer moves from surviving to belonging. This page collects the community-maintained essentials: what to do in the first week, the first month, and the first season."}]}, {"type": "paragraph", "content": [{"type": "text", "text": "In your first week, prioritize identity and money. Apply for a Social Insurance Number at any Service Canada office \u2014 it is free and required for employment. Open a newcomer bank account; most major banks waive fees for the first year. Get a local SIM card so government letters and employers can reach you, and register your address with your province''s health authority as soon as you are eligible."}]}, {"type": "paragraph", "content": [{"type": "text", "text": "In your first month, focus on housing and health coverage. Short-term rentals are normal while you learn the city; expect landlords to ask for a deposit, references, and sometimes a guarantor when you lack Canadian credit history. Provincial health insurance waiting periods vary \u2014 Ontario has none, while British Columbia can take up to three months \u2014 so arrange private bridging coverage where needed."}]}, {"type": "paragraph", "content": [{"type": "text", "text": "Credentials and work come next. If your profession is regulated, start the licensing process early through the provincial regulator; processing can take months. For non-regulated work, a Canadian-style one-page resume and a LinkedIn profile in English or French matter more than certificates. Settlement agencies offer free employment counselling in every major city and should be your first stop."}]}, {"type": "paragraph", "content": [{"type": "text", "text": "Finally, build community. Newcomers consistently report that local friendships, not paperwork, are what make a place feel like home. Libraries run free conversation circles, community centres run sports leagues, and diaspora associations \u2014 including the JapaConnect community here \u2014 can introduce you to people who made the same journey."}]}]}'::jsonb, 'Seed: settling-in essentials', 'approved',
 (SELECT id FROM users WHERE email='admin@japa.to'), (SELECT id FROM users WHERE email='admin@japa.to'), now(), false, '2e45ca76b7818256e5e1a39a442d505be1a5a170c36e6fc294bf3cbeae3f52ab', 'content'
FROM wiki_pages w JOIN spaces s ON s.id = w.space_id
WHERE s.slug='canada' AND w.slug='settling-in';

INSERT INTO contents (author_id, content_type, title, slug, body, body_html, field_values, status, visibility, is_locked, is_pinned, read_time_minutes, view_count, comment_count, share_count, reshare_count, created_at, updated_at, auto_hidden, seo_indexable, ai_exempt, ai_generated, vote_score, upvote_count, downvote_count, federate_opt_out, content_hash, guide_category, target_country, published_at)
VALUES
((SELECT id FROM users WHERE email='admin@japa.to'), 'guide', 'Your First 90 Days in Canada: A Settlement Playbook', 'settling-in-first-90-days-canada', 'The first ninety days set the trajectory of your settlement.
Week one: SIN, bank account, phone plan.
Month one: housing hunt and health registration.
Month two and three: credentials, work, and community.', '<p>The first ninety days set the trajectory of your settlement.</p><p>Week one: SIN, bank account, phone plan.</p><p>Month one: housing hunt and health registration.</p><p>Month two and three: credentials, work, and community.</p>', '{}'::jsonb, 'published', 'public', false, false, 4, 4, 0, 0, 0, now(), now(), false, true, false, false, 0, 0, 0, false, '7d33d64a84bf7a390ed959d706258f3b9cd282b42339869e792906b3f08edf1e', 'relocation', 'CA', now()),
((SELECT id FROM users WHERE email='admin@japa.to'), 'guide', 'Surviving Your First Canadian Winter', 'settling-in-winter-survival-canada', 'Canadian winters are manageable with preparation.
Layering matters more than a single expensive coat.
Watch for wind chill ratings, not just temperature.
Winter tires are mandatory in Quebec and essential elsewhere.', '<p>Canadian winters are manageable with preparation.</p><p>Layering matters more than a single expensive coat.</p><p>Watch for wind chill ratings, not just temperature.</p><p>Winter tires are mandatory in Quebec and essential elsewhere.</p>', '{}'::jsonb, 'published', 'public', false, false, 4, 2, 0, 0, 0, now(), now(), false, true, false, false, 0, 0, 0, false, 'd32dded0cfa242a5afbcc4af27ee2884fcc084333b6d77a82fe85c51b38391c0', 'relocation', 'CA', now()),
((SELECT id FROM users WHERE email='admin@japa.to'), 'guide', 'Opening Your First Canadian Bank Account', 'banking-newcomer-accounts-canada', 'Canada''s big five banks all offer newcomer packages.
Most waive monthly fees for the first year.
Bring your passport and immigration documents.
Ask specifically about newcomer credit cards — they build history.', '<p>Canada''s big five banks all offer newcomer packages.</p><p>Most waive monthly fees for the first year.</p><p>Bring your passport and immigration documents.</p><p>Ask specifically about newcomer credit cards — they build history.</p>', '{}'::jsonb, 'published', 'public', false, false, 4, 140, 0, 0, 0, now(), now(), false, true, false, false, 0, 0, 0, false, '29168554a7569a10e234ea96d62abd62c3de6af5c71cb805561bc0e7f0737560', 'banking', 'CA', now()),
((SELECT id FROM users WHERE email='admin@japa.to'), 'guide', 'Building Canadian Credit From Zero', 'banking-credit-score-canada-guide', 'Newcomers start with no Canadian credit history.
A secured credit card is the fastest legitimate start.
Pay the full balance monthly; utilization under 30 percent.
Expect a meaningful score within six months.', '<p>Newcomers start with no Canadian credit history.</p><p>A secured credit card is the fastest legitimate start.</p><p>Pay the full balance monthly; utilization under 30 percent.</p><p>Expect a meaningful score within six months.</p>', '{}'::jsonb, 'published', 'public', false, false, 4, 118, 0, 0, 0, now(), now(), false, true, false, false, 0, 0, 0, false, '4d84a2d032c90289438c7b1ede565eefd52ceacf5247ac144d49480b0d25ada8', 'banking', 'CA', now());
