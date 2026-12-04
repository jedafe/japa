-- Widen comparison_values.value_rating from numeric(12,2) to numeric(20,6).
-- numeric(12,2) silently rounds high-precision numbers at insert (exchange
-- rates, per-unit prices) and caps at 10 integer digits. 6 decimal places
-- cover currency rates and measurement-style dimensions; 14 integer digits
-- cover population-scale values.
ALTER TABLE comparison_values ALTER COLUMN value_rating TYPE numeric(20,6);
