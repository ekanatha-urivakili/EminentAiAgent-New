DROP TABLE IF EXISTS job_results;
DROP TABLE IF EXISTS job_runs;
DROP TABLE IF EXISTS job_listings;
DROP TABLE IF EXISTS job_profiles;
DELETE FROM work_items WHERE kind = 'job_search';
