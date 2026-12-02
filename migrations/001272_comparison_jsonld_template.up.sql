-- 001272_comparison_jsonld_template.up.sql
-- §26/§30: comparison detail pages emit full machine-readable structured
-- data. The admin-manageable template supplies the WebPage/ItemList shell;
-- the comparison service injects the dynamic itemListElement rows and
-- matrix-cell PropertyValue facts at render time because the scalar template
-- interpolator cannot represent the items×dimensions matrix.

BEGIN;

INSERT INTO content_type_jsonld_templates (content_type, template, is_active)
VALUES (
	'comparison',
	'{"@type": "WebPage", "@context": "https://schema.org", "@id": "{{canonical_url}}", "url": "{{canonical_url}}", "name": "{{title}}", "description": "{{description}}", "image": "{{cover_image_url}}", "author": {"url": "{{author_profile_url}}", "name": "{{author_name}}", "@type": "Person"}, "publisher": {"logo": {"url": "https://japa.to/logo.png", "@type": "ImageObject"}, "name": "JapaConnect", "@type": "Organization"}, "datePublished": "{{published_at}}", "dateModified": "{{updated_at}}", "mainEntity": {"@type": "ItemList", "@id": "{{canonical_url}}#comparison", "name": "{{title}}", "itemListOrder": "https://schema.org/ItemListOrderAscending", "numberOfItems": 0, "itemListElement": []}}'::jsonb,
	true
)
ON CONFLICT (content_type) DO NOTHING;

COMMIT;
