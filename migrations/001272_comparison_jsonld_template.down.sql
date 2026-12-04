-- 001272_comparison_jsonld_template.down.sql
-- Removes the seeded comparison template only when it still carries the
-- seed body — an admin-edited template survives rollback.

BEGIN;

DELETE FROM content_type_jsonld_templates
WHERE content_type = 'comparison'
  AND template = '{"@type": "WebPage", "@context": "https://schema.org", "@id": "{{canonical_url}}", "url": "{{canonical_url}}", "name": "{{title}}", "description": "{{description}}", "image": "{{cover_image_url}}", "author": {"url": "{{author_profile_url}}", "name": "{{author_name}}", "@type": "Person"}, "publisher": {"logo": {"url": "https://japa.to/logo.png", "@type": "ImageObject"}, "name": "JapaConnect", "@type": "Organization"}, "datePublished": "{{published_at}}", "dateModified": "{{updated_at}}", "mainEntity": {"@type": "ItemList", "@id": "{{canonical_url}}#comparison", "name": "{{title}}", "itemListOrder": "https://schema.org/ItemListOrderAscending", "numberOfItems": 0, "itemListElement": []}}'::jsonb;

COMMIT;
