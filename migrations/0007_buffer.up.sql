-- New accounts get Buffer from the catalog. This adds it to accounts that already have their list.
INSERT INTO connectors (id, user_id, name, transport, config_json, enabled, policy_profile)
SELECT gen_random_uuid(), u.user_id, 'Buffer', 'streamable_http',
       '{"slug":"buffer","description":"Post pictures and GIFs to your social channels. Nothing is sent until you confirm it.","roles":["product_manager"],"builtin":true}'::jsonb,
       false, 'ask'
  FROM (SELECT DISTINCT user_id FROM connectors) u
ON CONFLICT (user_id, name) DO NOTHING;
