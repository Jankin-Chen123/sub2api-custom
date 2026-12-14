export default {
  title: 'Model catalog verification',
  description: 'Verification uses the saved account configuration. Save any changes you want to include.',
  verify: 'Verify model catalog',
  checking: 'Verifying',
  requestFailed: 'Verification could not be completed. Try again in a moment.',
  states: {
    not_checked: 'Awaiting verification',
    verified: 'Catalog checked',
    unavailable: 'Catalog temporarily unavailable',
    unsupported: 'Catalog verification unavailable for this account',
    stale: 'Verification expired'
  },
  checkedAt: 'Last checked',
  mappings: 'Saved model mappings',
  noMappings: 'No saved model mappings to check.',
  listingHint: 'Listed models can be tried. The catalog may be incomplete. A successful model request confirms availability.',
  requestedModel: 'Requested model',
  upstreamModel: 'Upstream model',
  mappingStatus: {
    listed: 'Listed in catalog',
    not_listed: 'Unlisted in catalog',
    unverifiable: 'Unable to verify'
  },
  cooldowns: 'Active model cooldowns',
  noCooldowns: 'No active model cooldowns.',
  cooldownExpiresAt: 'Cooldown until',
  recoveredModels: 'Cooldowns cleared by verification'
}
