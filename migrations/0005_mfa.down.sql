ALTER TABLE sessions DROP COLUMN IF EXISTS reauth_at;
DROP TABLE IF EXISTS auth_challenges;
DROP TABLE IF EXISTS passkeys;
DROP TABLE IF EXISTS mfa_recovery_codes;
DROP TABLE IF EXISTS user_mfa;
