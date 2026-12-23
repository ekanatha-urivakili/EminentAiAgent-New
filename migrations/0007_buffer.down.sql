-- Also removes the stored sign-in, which cascades from the connector.
DELETE FROM connectors WHERE name = 'Buffer' AND config_json->>'slug' = 'buffer';
