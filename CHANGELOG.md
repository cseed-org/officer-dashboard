# Changelog

## [1.7.0](https://github.com/cseed-org/officer-dashboard/compare/v1.6.1...v1.7.0) (2026-12-31)


### Features

* **contacts:** custom contact types with colors ([#545](https://github.com/cseed-org/officer-dashboard/issues/545)) ([5e2681c](https://github.com/cseed-org/officer-dashboard/commit/5e2681cf07223879baeea6136d1e0028d1aac359))
* **meetings:** record a meeting with Dobby from Meeting Notes ([#539](https://github.com/cseed-org/officer-dashboard/issues/539)) ([fae510a](https://github.com/cseed-org/officer-dashboard/commit/fae510a048359248a8245e4fe5f91ab8a9665d7e))


### Dependencies

* update ws in the backup sink ([#546](https://github.com/cseed-org/officer-dashboard/issues/546)) ([d049463](https://github.com/cseed-org/officer-dashboard/commit/d0494633f2abe200dd366de6c529868c0db0b135))

## [1.6.1](https://github.com/cseed-org/officer-dashboard/compare/v1.6.0...v1.6.1) (2026-12-28)


### Dependencies

* update base images, cloudflared, Astro and the release App action ([#538](https://github.com/cseed-org/officer-dashboard/issues/538)) ([4dbbf4b](https://github.com/cseed-org/officer-dashboard/commit/4dbbf4bfd76f7d64697c2153f2387f5968585704))

## [1.6.0](https://github.com/cseed-org/officer-dashboard/compare/v1.5.0...v1.6.0) (2026-12-28)


### Features

* **dobby:** show Dobby's page and sign officers in to it ([#512](https://github.com/cseed-org/officer-dashboard/issues/512)) ([d6e4f6a](https://github.com/cseed-org/officer-dashboard/commit/d6e4f6a57db1cc2de7c39a7ea009dd2afd78d2bf))
* **members:** show each member's Discord account ([#525](https://github.com/cseed-org/officer-dashboard/issues/525)) ([1030d26](https://github.com/cseed-org/officer-dashboard/commit/1030d26a7b9eeb4c978e63544d10e6dd0c0f332f))


### Bug Fixes

* **calendar:** read an event together with its invitees ([#527](https://github.com/cseed-org/officer-dashboard/issues/527)) ([626272d](https://github.com/cseed-org/officer-dashboard/commit/626272d27ad61186c9de00b2a4ccf93aabdd9b94))

## [1.5.0](https://github.com/cseed-org/officer-dashboard/compare/v1.4.2...v1.5.0) (2026-12-28)


### Features

* add meeting notes with drafts, sharing and private notes ([#515](https://github.com/cseed-org/officer-dashboard/issues/515)) ([bb42df0](https://github.com/cseed-org/officer-dashboard/commit/bb42df0a5485cad1de491469a5ddbc8a829a23a7))
* **api:** add service token scopes and routes for Dobby ([#508](https://github.com/cseed-org/officer-dashboard/issues/508)) ([f277fbb](https://github.com/cseed-org/officer-dashboard/commit/f277fbb23ae538cce250fe2b04600f9fdae67e02))
* **api:** let Dobby check an address, set a calendar email and change meeting guests ([#518](https://github.com/cseed-org/officer-dashboard/issues/518)) ([8ca0ebb](https://github.com/cseed-org/officer-dashboard/commit/8ca0ebb55207c7a799972f04d8af37d96cd5898f))
* **events:** internal notes and a separate Luma description ([#516](https://github.com/cseed-org/officer-dashboard/issues/516)) ([684d67f](https://github.com/cseed-org/officer-dashboard/commit/684d67f6fa83ce077e362f6a2bd6bd29b4e20535))
* **launchpad:** let the Discord bot read who is a builder or mentor ([#507](https://github.com/cseed-org/officer-dashboard/issues/507)) ([089cbed](https://github.com/cseed-org/officer-dashboard/commit/089cbedee879bb2d1f0f5623934bba5777dd9290))
* **members:** show and save several majors for a member ([#502](https://github.com/cseed-org/officer-dashboard/issues/502)) ([a358459](https://github.com/cseed-org/officer-dashboard/commit/a3584592500f87238e32fafe610528b01b6848b7))
* **officers:** invite a group with one link ([#510](https://github.com/cseed-org/officer-dashboard/issues/510)) ([99ef518](https://github.com/cseed-org/officer-dashboard/commit/99ef518b177737f95b13d2ac10d9e188092c8a84))
* **settings:** let owners change the Discord bot's settings ([#513](https://github.com/cseed-org/officer-dashboard/issues/513)) ([7322f2d](https://github.com/cseed-org/officer-dashboard/commit/7322f2ddb0c3a4251931d92583ef859f59827829))
* **settings:** show whether the Discord bots are running ([#514](https://github.com/cseed-org/officer-dashboard/issues/514)) ([0d21c70](https://github.com/cseed-org/officer-dashboard/commit/0d21c703c70007b7bb59ab1f01a904dc91e5f68e))
* **settings:** show which settings the Discord bot really uses ([#519](https://github.com/cseed-org/officer-dashboard/issues/519)) ([f56bc88](https://github.com/cseed-org/officer-dashboard/commit/f56bc88797ae7c0a7f28c4033efc2835976e4201))


### Bug Fixes

* **backups:** keep older snapshots when the upload credentials are misused ([#506](https://github.com/cseed-org/officer-dashboard/issues/506)) ([c6c2916](https://github.com/cseed-org/officer-dashboard/commit/c6c29163266bd2436ff1029475dc18db77c1e4af))
* **mcp:** refuse agent requests over plain http and mark tools that email people ([#511](https://github.com/cseed-org/officer-dashboard/issues/511)) ([1855952](https://github.com/cseed-org/officer-dashboard/commit/18559526fef1823c9d171d6bf5eeafa6d453305c))
* **web:** keep a panel's unsaved and saving guards per form ([#517](https://github.com/cseed-org/officer-dashboard/issues/517)) ([e363349](https://github.com/cseed-org/officer-dashboard/commit/e36334966bab4c078c3568cc70cfef39626bd95f))

## [1.4.2](https://github.com/cseed-org/officer-dashboard/compare/v1.4.1...v1.4.2) (2026-12-26)


### Performance

* **jobs:** make member sync, guest matching and Drive jobs cheaper ([#496](https://github.com/cseed-org/officer-dashboard/issues/496)) ([b1f2058](https://github.com/cseed-org/officer-dashboard/commit/b1f20582e0385bf0147bb3433a9dadd7ea41a3b5))
* **members:** read the directory once when a merge checks whose things are ([#500](https://github.com/cseed-org/officer-dashboard/issues/500)) ([200018a](https://github.com/cseed-org/officer-dashboard/commit/200018a8e3bc8ccaddf63f8b26a57a2c62f06ef6))
* **web:** keep the event rows as they are while someone types a search ([#495](https://github.com/cseed-org/officer-dashboard/issues/495)) ([1313294](https://github.com/cseed-org/officer-dashboard/commit/13132941bf31d0ccfff10510dd6fd572eeba9af7))

## [1.4.1](https://github.com/cseed-org/officer-dashboard/compare/v1.4.0...v1.4.1) (2026-12-26)


### Bug Fixes

* **members:** merge on the membership site's own tables ([#493](https://github.com/cseed-org/officer-dashboard/issues/493)) ([6981a7d](https://github.com/cseed-org/officer-dashboard/commit/6981a7d413d8d7bc49536be06bb583dab66b34ad))


### Performance

* **api:** make people, event, search and analytics pages cheaper ([#497](https://github.com/cseed-org/officer-dashboard/issues/497)) ([d1ee27b](https://github.com/cseed-org/officer-dashboard/commit/d1ee27b00fbd07b099bbbc307b27df7839c075a8))
* **backups:** halve an update's checkpoint time and stream snapshot chunks ([#494](https://github.com/cseed-org/officer-dashboard/issues/494)) ([60617e7](https://github.com/cseed-org/officer-dashboard/commit/60617e75e288990d5ffceba0b08fcffa6c0d87a0))

## [1.4.0](https://github.com/cseed-org/officer-dashboard/compare/v1.3.1...v1.4.0) (2026-12-26)


### Features

* **members:** compare, merge and undo two member records ([#487](https://github.com/cseed-org/officer-dashboard/issues/487)) ([3fd4fcd](https://github.com/cseed-org/officer-dashboard/commit/3fd4fcd84defa5a10d79b71fe56fa2e47629ab81))
* **members:** let officers merge two records of one member ([#490](https://github.com/cseed-org/officer-dashboard/issues/490)) ([9afdd8d](https://github.com/cseed-org/officer-dashboard/commit/9afdd8d7eae7369f594aca9bbf58bf5b15c8f2c8))
* **members:** link an officer to their member record ([#470](https://github.com/cseed-org/officer-dashboard/issues/470)) ([ed8aba4](https://github.com/cseed-org/officer-dashboard/commit/ed8aba48960e5b9b945a1854743942990bca4ad6))
* **members:** link officers to their member record in the dashboard ([#479](https://github.com/cseed-org/officer-dashboard/issues/479)) ([319d1f6](https://github.com/cseed-org/officer-dashboard/commit/319d1f67a5e70bc94ced2e4a45b31fdbe7e90cfe))
* **members:** list member records that may be one person ([#464](https://github.com/cseed-org/officer-dashboard/issues/464)) ([b3b4d6a](https://github.com/cseed-org/officer-dashboard/commit/b3b4d6a0caacb046cab30506cad69acdb039b3a4))
* **members:** mark a member as a former officer, and list each person once ([#485](https://github.com/cseed-org/officer-dashboard/issues/485)) ([e15cdc3](https://github.com/cseed-org/officer-dashboard/commit/e15cdc31e3d56ed5f96a6b367afea77c0871cb3e))
* **members:** the requests for merging two members, switched off ([#486](https://github.com/cseed-org/officer-dashboard/issues/486)) ([7a77f43](https://github.com/cseed-org/officer-dashboard/commit/7a77f43066e307c5533df621a05ae8d21f3d784c))
* **officers:** make someone a former officer ([#478](https://github.com/cseed-org/officer-dashboard/issues/478)) ([bf1a9cd](https://github.com/cseed-org/officer-dashboard/commit/bf1a9cd19907b101bf7b01ef3f5f49e1b101a85a))


### Bug Fixes

* **backup:** never migrate the database from drive-backup ([#481](https://github.com/cseed-org/officer-dashboard/issues/481)) ([b35d373](https://github.com/cseed-org/officer-dashboard/commit/b35d37317f58e0d063e2a303885f3e6e620f129e))
* **finance:** offer only the moves an officer still has after a change ([#472](https://github.com/cseed-org/officer-dashboard/issues/472)) ([5ab3d18](https://github.com/cseed-org/officer-dashboard/commit/5ab3d18036b097826728906d1ea725fd3f0333e9))
* **members:** keep a member's record when Cloudflare refuses their removal ([#492](https://github.com/cseed-org/officer-dashboard/issues/492)) ([1b1972b](https://github.com/cseed-org/officer-dashboard/commit/1b1972b3977e8af8e228b0d15dc4c9489442ab95))
* **members:** make member administration consistent for agents ([#473](https://github.com/cseed-org/officer-dashboard/issues/473)) ([addf71f](https://github.com/cseed-org/officer-dashboard/commit/addf71f97a01efd6758d0be4a7ca2c3277fa33ff))
* **members:** use one rule for which member an officer is ([#466](https://github.com/cseed-org/officer-dashboard/issues/466)) ([0463c5d](https://github.com/cseed-org/officer-dashboard/commit/0463c5df52836b57d832b6526523312c8bf368a7))
* **server:** stop the same way after a signal, a listener error or a failed start ([#474](https://github.com/cseed-org/officer-dashboard/issues/474)) ([8152045](https://github.com/cseed-org/officer-dashboard/commit/81520454a5fe43bc420ba60f5f08826c8127d9eb))

## [1.3.1](https://github.com/cseed-org/officer-dashboard/compare/v1.3.0...v1.3.1) (2026-12-24)


### Bug Fixes

* **web:** finish the last plain faults in fields, menus and texts ([#461](https://github.com/cseed-org/officer-dashboard/issues/461)) ([f20bef5](https://github.com/cseed-org/officer-dashboard/commit/f20bef5b7907c1e8b7e061415384e7e304d160a0))
* **web:** finish the small faults left in forms, dialogs and names ([#459](https://github.com/cseed-org/officer-dashboard/issues/459)) ([1009d46](https://github.com/cseed-org/officer-dashboard/commit/1009d466fd0cd0561706f9999b7aee34d753e0c6))
* **web:** put lists in cards and rare actions in the More menu ([#454](https://github.com/cseed-org/officer-dashboard/issues/454)) ([b9df015](https://github.com/cseed-org/officer-dashboard/commit/b9df015894246d600021592159f1dc3e29189755))

## [1.3.0](https://github.com/cseed-org/officer-dashboard/compare/v1.2.3...v1.3.0) (2026-12-24)


### Features

* **events:** show events as a timeline with completed ones folded away ([#451](https://github.com/cseed-org/officer-dashboard/issues/451)) ([4220d34](https://github.com/cseed-org/officer-dashboard/commit/4220d34ef6eb98481270b32788190026fd7dc927))
* **web:** give every page title the size and place of the calendar's month ([#452](https://github.com/cseed-org/officer-dashboard/issues/452)) ([7529472](https://github.com/cseed-org/officer-dashboard/commit/7529472b359aab9141c79f73e2ca2373b0d83a52))


### Bug Fixes

* correct outdated comments and texts in the app ([#445](https://github.com/cseed-org/officer-dashboard/issues/445)) ([bdeefa5](https://github.com/cseed-org/officer-dashboard/commit/bdeefa5532c8f5cdade01fb81f48468b59a81830))
* correct the last outdated texts from the docs recheck ([#446](https://github.com/cseed-org/officer-dashboard/issues/446)) ([324f693](https://github.com/cseed-org/officer-dashboard/commit/324f693159bdb71c194b2fea208be34aa181a1d8))
* **web:** ask with one shared dialog and correct visible faults ([#448](https://github.com/cseed-org/officer-dashboard/issues/448)) ([b510a57](https://github.com/cseed-org/officer-dashboard/commit/b510a5738244918f18f9e199fc44220fea7947ad))
* **web:** correct faults on Home, Settings, Buildspace and the portal ([#449](https://github.com/cseed-org/officer-dashboard/issues/449)) ([10a3d2f](https://github.com/cseed-org/officer-dashboard/commit/10a3d2f59782dc2aa7434f6de91593f070de5870))
* **web:** correct faults on People, Finance, Events and Design ([#450](https://github.com/cseed-org/officer-dashboard/issues/450)) ([78a4f10](https://github.com/cseed-org/officer-dashboard/commit/78a4f101cdf4cb3af3c4ceedb38f32d36e5d274b))


### Dependencies

* update playwright to 1.66.1 ([#402](https://github.com/cseed-org/officer-dashboard/issues/402)) ([f82bf6d](https://github.com/cseed-org/officer-dashboard/commit/f82bf6d8ecdb3c0453b4d3388aae16c97c1927ac))

## [1.2.3](https://github.com/cseed-org/officer-dashboard/compare/v1.2.2...v1.2.3) (2026-12-22)


### Bug Fixes

* **access:** checks that can fail, and clear pause reasons ([#401](https://github.com/cseed-org/officer-dashboard/issues/401)) ([fdf9f2a](https://github.com/cseed-org/officer-dashboard/commit/fdf9f2a23922c09944a4fdc9b1160eb0abcf4eea))
* **access:** clear false alarms and finish removals in the sign-in sync ([#376](https://github.com/cseed-org/officer-dashboard/issues/376)) ([3e872f8](https://github.com/cseed-org/officer-dashboard/commit/3e872f8dbd940d482faa8d0621fda6884ce2218e))
* **api:** the old Launchpad addresses and the old field names accessEmail and subteamId are gone ([#433](https://github.com/cseed-org/officer-dashboard/issues/433)) ([356853b](https://github.com/cseed-org/officer-dashboard/commit/356853ba7281e195bbb530dff39025d0bdaddc4c))
* **auth:** archived builders can sign out, simpler session code ([9fdb030](https://github.com/cseed-org/officer-dashboard/commit/9fdb03030f9f93ff3cd2723b3c9590d6c4ae7617))
* **auth:** keep links, errors and sign-out right around a session ([#328](https://github.com/cseed-org/officer-dashboard/issues/328)) ([dc189f3](https://github.com/cseed-org/officer-dashboard/commit/dc189f34f698061bf977e3e6397415d196d6c9c6))
* **backup:** clearer Drive messages and one Drive selection ([#395](https://github.com/cseed-org/officer-dashboard/issues/395)) ([67af88a](https://github.com/cseed-org/officer-dashboard/commit/67af88aea2be64f918481564323d2f9ccb72cef0))
* **backup:** more backup fixes ([#372](https://github.com/cseed-org/officer-dashboard/issues/372)) ([357fdfc](https://github.com/cseed-org/officer-dashboard/commit/357fdfc15f7240e2a5ab40d69ec146cfd08caca8))
* **backup:** remaining backup fixes ([#385](https://github.com/cseed-org/officer-dashboard/issues/385)) ([387dd7c](https://github.com/cseed-org/officer-dashboard/commit/387dd7c7d8e5a34ecaf2f2518a442ed87b5a2366))
* **backup:** retry, replace and clean up Drive copies reliably ([#316](https://github.com/cseed-org/officer-dashboard/issues/316)) ([417cf71](https://github.com/cseed-org/officer-dashboard/commit/417cf71b00f062bbe211c85b0d5da0426c2821b4))
* **calendar:** added and removed dates stay when the repeat changes and move along with the series ([#434](https://github.com/cseed-org/officer-dashboard/issues/434)) ([c4da940](https://github.com/cseed-org/officer-dashboard/commit/c4da9402322eaf750616d96e7e27d7127707a527))
* **calendar:** agent guest emails and deleted Google calendars ([#388](https://github.com/cseed-org/officer-dashboard/issues/388)) ([3f89d2b](https://github.com/cseed-org/officer-dashboard/commit/3f89d2bb2cddc8731c9cef686bdf0697bed18489))
* **calendar:** dates added in Google to a repeating event show in the calendar and in officers' copies ([#434](https://github.com/cseed-org/officer-dashboard/issues/434)) ([c4da940](https://github.com/cseed-org/officer-dashboard/commit/c4da9402322eaf750616d96e7e27d7127707a527))
* **calendar:** email and record calendar changes right ([#398](https://github.com/cseed-org/officer-dashboard/issues/398)) ([35389ed](https://github.com/cseed-org/officer-dashboard/commit/35389ed0af648cfbb0d93c788d6f2badebbb8c00))
* **calendar:** keep Google edits, guest emails and late meetings right ([#315](https://github.com/cseed-org/officer-dashboard/issues/315)) ([a341b74](https://github.com/cseed-org/officer-dashboard/commit/a341b749846cf7fca28a29847c5315568cc743ff))
* **calendar:** read each program once, and tidy the calendar ([#430](https://github.com/cseed-org/officer-dashboard/issues/430)) ([e33c9a2](https://github.com/cseed-org/officer-dashboard/commit/e33c9a2af65dc250ef9d6e4e6eb2a23bb28ac82e))
* **calendar:** retiring an old personal Google grant no longer ends access that Drive or the club calendar still uses ([#434](https://github.com/cseed-org/officer-dashboard/issues/434)) ([c4da940](https://github.com/cseed-org/officer-dashboard/commit/c4da9402322eaf750616d96e7e27d7127707a527))
* **contacts:** keep a colleague's first notes in view after they stop typing ([#431](https://github.com/cseed-org/officer-dashboard/issues/431)) ([7ed6215](https://github.com/cseed-org/officer-dashboard/commit/7ed621531f345de674a1d588a7d5e80d80c237e8))
* **deploy:** keep what was written once an update is live ([#400](https://github.com/cseed-org/officer-dashboard/issues/400)) ([113bf83](https://github.com/cseed-org/officer-dashboard/commit/113bf8390184b5f678163046dc18b6d864da7c75))
* **deploy:** survive a stopped update and report failed ones once ([#331](https://github.com/cseed-org/officer-dashboard/issues/331)) ([702cb80](https://github.com/cseed-org/officer-dashboard/commit/702cb807b91b5f53e37a74fe427eec583a6b456f))
* **design:** a card shows the first name when the name starts with a space ([#436](https://github.com/cseed-org/officer-dashboard/issues/436)) ([4b2949d](https://github.com/cseed-org/officer-dashboard/commit/4b2949da7b1c577fa2cb9e21dd5aea6913b03079))
* **design:** close unused live streams, keep the record limit ([#429](https://github.com/cseed-org/officer-dashboard/issues/429)) ([e1e3634](https://github.com/cseed-org/officer-dashboard/commit/e1e3634df1e67e0d669d434133e50b5bdeb5ce30))
* **design:** keep colleagues' edits, links and typed text when saving ([#380](https://github.com/cseed-org/officer-dashboard/issues/380)) ([edbd8ba](https://github.com/cseed-org/officer-dashboard/commit/edbd8ba7b67ee80c6f3754b9b21dbcef59194aaf))
* **design:** signing out clears unsent contact and design request drafts ([#434](https://github.com/cseed-org/officer-dashboard/issues/434)) ([c4da940](https://github.com/cseed-org/officer-dashboard/commit/c4da9402322eaf750616d96e7e27d7127707a527))
* **events:** keep covers, folders and event health right ([#396](https://github.com/cseed-org/officer-dashboard/issues/396)) ([0b4c5db](https://github.com/cseed-org/officer-dashboard/commit/0b4c5db788c8e6c96e724756003dfe8a9e6c5036))
* **events:** keep dashboard edits, dates and guests right with Luma ([#317](https://github.com/cseed-org/officer-dashboard/issues/317)) ([0988eee](https://github.com/cseed-org/officer-dashboard/commit/0988eee4a236b74bcae00760552a051927ff9b64))
* **events:** Luma permissions and sync fixes ([#374](https://github.com/cseed-org/officer-dashboard/issues/374)) ([63168d6](https://github.com/cseed-org/officer-dashboard/commit/63168d695a0849de663ca527922d6fa25a6dbb29))
* **events:** more Luma and event fixes ([#370](https://github.com/cseed-org/officer-dashboard/issues/370)) ([2f28ed0](https://github.com/cseed-org/officer-dashboard/commit/2f28ed030e9aecd53a0ac00e4014c70b1fe2b0fb))
* **events:** remaining event fixes in the events API ([#384](https://github.com/cseed-org/officer-dashboard/issues/384)) ([8f47f2a](https://github.com/cseed-org/officer-dashboard/commit/8f47f2aba479446cf47834b8871c1358e9c9fe96))
* **finance:** link late receipts, hide private drafts the same way everywhere ([9fdb030](https://github.com/cseed-org/officer-dashboard/commit/9fdb03030f9f93ff3cd2723b3c9590d6c4ae7617))
* **finance:** never overwrite a budget unseen, and tidy up ([#404](https://github.com/cseed-org/officer-dashboard/issues/404)) ([8370ef4](https://github.com/cseed-org/officer-dashboard/commit/8370ef4c23536aa62d58f7eed26a80249c9055fa))
* **finance:** show the right years, sums and hold reasons ([#377](https://github.com/cseed-org/officer-dashboard/issues/377)) ([45a729a](https://github.com/cseed-org/officer-dashboard/commit/45a729a2971ebdd0f325b98f1dd8370b5e4ccdd4))
* **home:** count Home's event figures right ([#392](https://github.com/cseed-org/officer-dashboard/issues/392)) ([2f970f3](https://github.com/cseed-org/officer-dashboard/commit/2f970f354dbdd7b0e96572a2844fbec472b8c01e))
* **home:** one fiscal year in the check-in tile, keep the focus when resizing ([#410](https://github.com/cseed-org/officer-dashboard/issues/410)) ([be669b2](https://github.com/cseed-org/officer-dashboard/commit/be669b20c72193d3be94e8cd62dc854e5841289c))
* **home:** show the right figures and keep layout edits ([#334](https://github.com/cseed-org/officer-dashboard/issues/334)) ([b834b65](https://github.com/cseed-org/officer-dashboard/commit/b834b65f5d0c053479f5dc5d7f1bd73e45071590))
* **launchpad:** keep a builder’s member record when the member list syncs ([9fdb030](https://github.com/cseed-org/officer-dashboard/commit/9fdb03030f9f93ff3cd2723b3c9590d6c4ae7617))
* **mcp:** connecting an agent during account setup says why it stopped ([#433](https://github.com/cseed-org/officer-dashboard/issues/433)) ([356853b](https://github.com/cseed-org/officer-dashboard/commit/356853ba7281e195bbb530dff39025d0bdaddc4c))
* **mcp:** keep agent sign-in and tool calls within their limits ([#369](https://github.com/cseed-org/officer-dashboard/issues/369)) ([bcb3d76](https://github.com/cseed-org/officer-dashboard/commit/bcb3d765d05c62a193a4433ab9e4b874e7ac5bba))
* **mcp:** whole member export in pages, clear answers to malformed agent calls ([#430](https://github.com/cseed-org/officer-dashboard/issues/430)) ([e33c9a2](https://github.com/cseed-org/officer-dashboard/commit/e33c9a2af65dc250ef9d6e4e6eb2a23bb28ac82e))
* **members:** a member export that goes wrong while it is built shows an error, never a broken file ([#435](https://github.com/cseed-org/officer-dashboard/issues/435)) ([7604396](https://github.com/cseed-org/officer-dashboard/commit/76043960141e90782745fb6c3d9441e05823d7d6))
* **members:** give a builder their member record back when a removal is undone ([#427](https://github.com/cseed-org/officer-dashboard/issues/427)) ([620c8a5](https://github.com/cseed-org/officer-dashboard/commit/620c8a5612b330c749af98ee558f9e8d24934e91))
* **people:** import into the confirmed event and show failed requests ([#375](https://github.com/cseed-org/officer-dashboard/issues/375)) ([3ca4309](https://github.com/cseed-org/officer-dashboard/commit/3ca4309d4a9e564e602bc68b621058262d2dfb56))
* **people:** keep contact edits and tidy people code ([#387](https://github.com/cseed-org/officer-dashboard/issues/387)) ([0c2278d](https://github.com/cseed-org/officer-dashboard/commit/0c2278d3380dcdd44865a87660b9f47949450753))
* **people:** keep typed letters, and tidy the people pages and tests ([#406](https://github.com/cseed-org/officer-dashboard/issues/406)) ([4d7858a](https://github.com/cseed-org/officer-dashboard/commit/4d7858a2c0afe37ee34272aceff0f5cdc3c490da))
* **people:** keep typed notes and officer details safe ([#399](https://github.com/cseed-org/officer-dashboard/issues/399)) ([9a14fe8](https://github.com/cseed-org/officer-dashboard/commit/9a14fe8118f99b580e1541a28015706ac177a575))
* **people:** keep what is typed in an officer’s panel while the list refreshes ([#421](https://github.com/cseed-org/officer-dashboard/issues/421)) ([74098f1](https://github.com/cseed-org/officer-dashboard/commit/74098f161b68c8804aa951435262dca1413e6662))
* **programs:** an open track edit stays when the programs or tracks can't be loaded again ([#437](https://github.com/cseed-org/officer-dashboard/issues/437)) ([3703fa1](https://github.com/cseed-org/officer-dashboard/commit/3703fa1a73ef929860a875090573c3b3985d60d1))
* **programs:** check program times and offer only what the server accepts ([#394](https://github.com/cseed-org/officer-dashboard/issues/394)) ([1755beb](https://github.com/cseed-org/officer-dashboard/commit/1755beb8f3643554db155a86ae1140fc563bf6b2))
* **programs:** check the account again when a change is saved ([#405](https://github.com/cseed-org/officer-dashboard/issues/405)) ([f160bed](https://github.com/cseed-org/officer-dashboard/commit/f160bed847cd8415204d12c26e91350436d5a5b5))
* **programs:** show the right week, requests and account controls ([#381](https://github.com/cseed-org/officer-dashboard/issues/381)) ([da6fc7d](https://github.com/cseed-org/officer-dashboard/commit/da6fc7d0ee202fb692b7f6360265a0552b03ac78))
* **programs:** the track list updates at once after a save, and a slow list leaves an open edit alone ([#436](https://github.com/cseed-org/officer-dashboard/issues/436)) ([4b2949d](https://github.com/cseed-org/officer-dashboard/commit/4b2949da7b1c577fa2cb9e21dd5aea6913b03079))
* **server:** more data layer and API fixes ([#373](https://github.com/cseed-org/officer-dashboard/issues/373)) ([21d72ba](https://github.com/cseed-org/officer-dashboard/commit/21d72baee1d90daa3659e92b5b16a88770dcd842))
* **server:** report database and request errors as what they are ([#333](https://github.com/cseed-org/officer-dashboard/issues/333)) ([c2a01ad](https://github.com/cseed-org/officer-dashboard/commit/c2a01ad71bb6c84fa16bb0c735a2bce8569664bf))
* **settings:** clear messages when a key or a disconnect cannot be completed ([#430](https://github.com/cseed-org/officer-dashboard/issues/430)) ([e33c9a2](https://github.com/cseed-org/officer-dashboard/commit/e33c9a2af65dc250ef9d6e4e6eb2a23bb28ac82e))
* **settings:** deliver alerts after a failure and save only what changed ([22a3241](https://github.com/cseed-org/officer-dashboard/commit/22a3241e680da70f7ff42c87c3c19be643481eaa))
* **settings:** leave Settings safely with a pop-up open ([#393](https://github.com/cseed-org/officer-dashboard/issues/393)) ([130072f](https://github.com/cseed-org/officer-dashboard/commit/130072fe8085554b52d4cdc59fe5a41d10d43ca2))
* **settings:** LUMA_API_KEY_FILE and LUMA_WEBHOOK_SECRET_FILE are read now; a host that also sets the direct value keeps it and logs a warning ([22a3241](https://github.com/cseed-org/officer-dashboard/commit/22a3241e680da70f7ff42c87c3c19be643481eaa))
* **settings:** the officers page keeps typed text after a failed reload, and a replaced Google account loses its access ([#438](https://github.com/cseed-org/officer-dashboard/issues/438)) ([d855baa](https://github.com/cseed-org/officer-dashboard/commit/d855baa4236cae274ba0cf6e2ffae68ad3a50dc5))
* **settings:** two settings have a new name, rename them before you update: BOOTSTRAP_OWNER_DISCORD_ID and DRIVE_ROOT_FOLDER_ID ([#433](https://github.com/cseed-org/officer-dashboard/issues/433)) ([356853b](https://github.com/cseed-org/officer-dashboard/commit/356853ba7281e195bbb530dff39025d0bdaddc4c))
* **setup:** fewer Cloudflare requests, one message per missing permission ([#429](https://github.com/cseed-org/officer-dashboard/issues/429)) ([e1e3634](https://github.com/cseed-org/officer-dashboard/commit/e1e3634df1e67e0d669d434133e50b5bdeb5ce30))
* **setup:** keep old Cloudflare settings and Discord webhooks when a step fails ([#332](https://github.com/cseed-org/officer-dashboard/issues/332)) ([acfe261](https://github.com/cseed-org/officer-dashboard/commit/acfe261af297514d60452322a3beb2c82245bf02))
* **setup:** more setup and verify fixes ([#371](https://github.com/cseed-org/officer-dashboard/issues/371)) ([32e4c4e](https://github.com/cseed-org/officer-dashboard/commit/32e4c4efccb3e48aeffdd4bef21c762c4e7777d6))
* **setup:** onboarding tells a database error from a missing profile ([#431](https://github.com/cseed-org/officer-dashboard/issues/431)) ([7ed6215](https://github.com/cseed-org/officer-dashboard/commit/7ed621531f345de674a1d588a7d5e80d80c237e8))
* **setup:** report failed bundle writes and keep unsaved organization details ([#378](https://github.com/cseed-org/officer-dashboard/issues/378)) ([6ef69f4](https://github.com/cseed-org/officer-dashboard/commit/6ef69f47b4c5b93b52fabe4f602d7deb0bab8623))
* **web:** a dialog or side panel opened again while it closes keeps the focus and what you type ([#436](https://github.com/cseed-org/officer-dashboard/issues/436)) ([4b2949d](https://github.com/cseed-org/officer-dashboard/commit/4b2949da7b1c577fa2cb9e21dd5aea6913b03079))
* **web:** every long text field has the same line handle, with a menu that works on phones and by keyboard ([#434](https://github.com/cseed-org/officer-dashboard/issues/434)) ([c4da940](https://github.com/cseed-org/officer-dashboard/commit/c4da9402322eaf750616d96e7e27d7127707a527))


### Dependencies

* bump the minor-and-patch group across 1 directory with 2 updates ([#365](https://github.com/cseed-org/officer-dashboard/issues/365)) ([b0ca743](https://github.com/cseed-org/officer-dashboard/commit/b0ca7439fdc3d4bf1b0980b4965b044889a899e4))
* bump the minor-and-patch group across 1 directory with 9 updates ([#383](https://github.com/cseed-org/officer-dashboard/issues/383)) ([4a7ff98](https://github.com/cseed-org/officer-dashboard/commit/4a7ff98ea24ac14e1a6c892b2c4c90c4ae98ac19))
* bump the minor-and-patch group in /server with 2 updates ([#364](https://github.com/cseed-org/officer-dashboard/issues/364)) ([66a6334](https://github.com/cseed-org/officer-dashboard/commit/66a63348ec8d49a26a00a01625af4262a6193042))
* update domutils to 4.1.2 ([#439](https://github.com/cseed-org/officer-dashboard/issues/439)) ([0a8a8c4](https://github.com/cseed-org/officer-dashboard/commit/0a8a8c43c8c9557bb0f96092f69375790176de76))

## [1.2.2](https://github.com/cseed-org/officer-dashboard/compare/v1.2.1...v1.2.2) (2026-12-17)


### Bug Fixes

* **calendar:** rename Event to Meeting in the Create menu ([#360](https://github.com/cseed-org/officer-dashboard/issues/360)) ([859bdc2](https://github.com/cseed-org/officer-dashboard/commit/859bdc23929e20144d11ef07a7a9ba5910a6ea68))
* **home:** include personal meetings and show every entry on busy calendar days ([#362](https://github.com/cseed-org/officer-dashboard/issues/362)) ([30ad7c2](https://github.com/cseed-org/officer-dashboard/commit/30ad7c222998ab3a3264c50d2d2dc45f29eb716e))
* **intro:** accept 10 MiB photos and refract the backdrop through welcome lettering ([#361](https://github.com/cseed-org/officer-dashboard/issues/361)) ([045d131](https://github.com/cseed-org/officer-dashboard/commit/045d13193611e7871f5f29a9657ea18b870e2070)), refs [#359](https://github.com/cseed-org/officer-dashboard/issues/359)

## [1.2.1](https://github.com/cseed-org/officer-dashboard/compare/v1.2.0...v1.2.1) (2026-12-16)


### Bug Fixes

* **people:** accept member directory IDs longer than 64 characters ([#357](https://github.com/cseed-org/officer-dashboard/issues/357)) ([d69781f](https://github.com/cseed-org/officer-dashboard/commit/d69781fbc03bc4f8e1cf1636be72c316985dc785))

## [1.2.0](https://github.com/cseed-org/officer-dashboard/compare/v1.1.3...v1.2.0) (2026-12-16)


### Features

* **calendar:** mark a deadline as done ([#352](https://github.com/cseed-org/officer-dashboard/issues/352)) ([aff4bbf](https://github.com/cseed-org/officer-dashboard/commit/aff4bbf7f98f7b30aaa2151db8565ac9d3731fa1))


### Bug Fixes

* **calendar:** avoid duplicate officer invites and remove missing invitations after a full sync ([#348](https://github.com/cseed-org/officer-dashboard/issues/348)) ([8988d23](https://github.com/cseed-org/officer-dashboard/commit/8988d23e3fd1befdbf52a3c09e490222e2e41642))
* **calendar:** show every deadline and let people be added ([#350](https://github.com/cseed-org/officer-dashboard/issues/350)) ([7ac63c7](https://github.com/cseed-org/officer-dashboard/commit/7ac63c7ce14196679bf923eced0c4392fb821ddb))
* **people:** keep both people's edits to the welcome pictures ([#349](https://github.com/cseed-org/officer-dashboard/issues/349)) ([244aee6](https://github.com/cseed-org/officer-dashboard/commit/244aee68f827b1a9f4bf6e30b7b90463aed17830))


### Dependencies

* bump prosemirror-view ([#345](https://github.com/cseed-org/officer-dashboard/issues/345)) ([ccbb9ad](https://github.com/cseed-org/officer-dashboard/commit/ccbb9adcac2d7dbf073799d17b080fd9d097816d))
* update semver in /web ([#355](https://github.com/cseed-org/officer-dashboard/issues/355)) ([3f5e0bb](https://github.com/cseed-org/officer-dashboard/commit/3f5e0bba742fceb6ce2628bf0f0d51d37551bbc7))

## [1.1.3](https://github.com/cseed-org/officer-dashboard/compare/v1.1.2...v1.1.3) (2026-12-15)


### Bug Fixes

* **auth:** re-check permissions when connections change ([#329](https://github.com/cseed-org/officer-dashboard/issues/329)) ([eb2334d](https://github.com/cseed-org/officer-dashboard/commit/eb2334db01623e817aaa70f518894f0c593af6c6))
* **notes:** keep the newest saved text and bound live typing ([#310](https://github.com/cseed-org/officer-dashboard/issues/310)) ([3232e63](https://github.com/cseed-org/officer-dashboard/commit/3232e63b03f88f0f583f004b804d0c6f7be9878a))


### Dependencies

* bump cloudflare/cloudflared in /server/deploy ([#344](https://github.com/cseed-org/officer-dashboard/issues/344)) ([51669a6](https://github.com/cseed-org/officer-dashboard/commit/51669a6dad9a1f1303f3d156120f8a6c31d9cc83))

## [1.1.2](https://github.com/cseed-org/officer-dashboard/compare/v1.1.1...v1.1.2) (2026-12-14)


### Bug Fixes

* **calendar:** keep the shared calendar syncing past a failing meeting ([#309](https://github.com/cseed-org/officer-dashboard/issues/309)) ([9fd592e](https://github.com/cseed-org/officer-dashboard/commit/9fd592eb5a1f77ca52d5d02fc24db24aad978ba3))
* **events:** never create a second Luma event on retry ([#306](https://github.com/cseed-org/officer-dashboard/issues/306)) ([520f3b6](https://github.com/cseed-org/officer-dashboard/commit/520f3b6dd1e8ef7293e570ef91e1764609beb338))
* **finance:** stop double buying, lost budget edits and wrong fund totals ([09f88f4](https://github.com/cseed-org/officer-dashboard/commit/09f88f482bd928843c2b3d5ebdfb9b26003c0a7e))
* **finance:** with a fund chosen, budget totals leave out all-funds lines, so Remaining can go negative (tell the treasurer) ([09f88f4](https://github.com/cseed-org/officer-dashboard/commit/09f88f482bd928843c2b3d5ebdfb9b26003c0a7e))
* **people:** don't delete accounts or pictures as a side effect ([#308](https://github.com/cseed-org/officer-dashboard/issues/308)) ([7e91f7c](https://github.com/cseed-org/officer-dashboard/commit/7e91f7cb1cfd581a22ce3795c2bb44dcc0a47825))
* ship third-party licence texts and update dependencies ([#314](https://github.com/cseed-org/officer-dashboard/issues/314)) ([b6f5a5a](https://github.com/cseed-org/officer-dashboard/commit/b6f5a5a37a1c9074c3480d589fc2a0d05b20c556))

## [1.1.1](https://github.com/cseed-org/officer-dashboard/compare/v1.1.0...v1.1.1) (2026-12-14)


### Bug Fixes

* **update:** stop retrying a failing pre-update backup every five minutes ([#301](https://github.com/cseed-org/officer-dashboard/issues/301)) ([0353ac7](https://github.com/cseed-org/officer-dashboard/commit/0353ac7536872008930fdd6031b5d52a1bd3989f))

## [1.1.0](https://github.com/cseed-org/officer-dashboard/compare/v1.0.0...v1.1.0) (2026-12-14)


### Features

* **web:** Buildspace + Launchpad uses the shared tables, toolbar and pop-ups ([#300](https://github.com/cseed-org/officer-dashboard/issues/300)) ([a8f1fb4](https://github.com/cseed-org/officer-dashboard/commit/a8f1fb495901593f6a097872af9aca03afa3842b))
* **web:** full-width pages, one info box size and one page header ([#264](https://github.com/cseed-org/officer-dashboard/issues/264)) ([614fe80](https://github.com/cseed-org/officer-dashboard/commit/614fe8099ca8989aa3c1242d4044ca0359dc1f4e))


### Bug Fixes

* **contract:** stop the contract check failing on fixed dates ([#298](https://github.com/cseed-org/officer-dashboard/issues/298)) ([712b965](https://github.com/cseed-org/officer-dashboard/commit/712b965c829d07d4304706e2b3c927fd34343ac1))
* **rehearsal:** isolate the update rehearsal from a real install ([#297](https://github.com/cseed-org/officer-dashboard/issues/297)) ([fccbfd1](https://github.com/cseed-org/officer-dashboard/commit/fccbfd14a2c57375fdce10a5244dad86a99f9849))
* **restore:** make the offline restore work without /data ([#296](https://github.com/cseed-org/officer-dashboard/issues/296)) ([39f510b](https://github.com/cseed-org/officer-dashboard/commit/39f510b4897cf78258118018e30f96faf80c7862))
* **update:** never roll back from an incomplete checkpoint ([#295](https://github.com/cseed-org/officer-dashboard/issues/295)) ([7d68c05](https://github.com/cseed-org/officer-dashboard/commit/7d68c0524cca190e5970544120925dd8ebf1adbb))

## [1.0.0](https://github.com/cseed-org/officer-dashboard/compare/v0.24.1...v1.0.0) (2026-12-13)


### Features

* a six-stop dashboard tour, once for everyone ([#256](https://github.com/cseed-org/officer-dashboard/issues/256)) ([69e5b61](https://github.com/cseed-org/officer-dashboard/commit/69e5b616b4152354aeac3ba82eef732e9368f89c))
* **calendar:** headline month, pill view switch, thin scrollbars and Create → Event / Deadline ([#241](https://github.com/cseed-org/officer-dashboard/issues/241)) ([5728710](https://github.com/cseed-org/officer-dashboard/commit/572871030fa60142d6f7d6bb64e956f2bbc90823))
* **design,finance:** the Tidy Design and Requests & Finance pages ([#251](https://github.com/cseed-org/officer-dashboard/issues/251)) ([0c80e3f](https://github.com/cseed-org/officer-dashboard/commit/0c80e3fe3dbe9d6855affc0e0bc77fafe3ff8336))
* **events:** the Tidy Events page, event form and shared pieces ([#248](https://github.com/cseed-org/officer-dashboard/issues/248)) ([604fee5](https://github.com/cseed-org/officer-dashboard/commit/604fee5a77f1e965cf6301a5ded671306c407799))
* **members:** Remove, Undo and Delete take rows in linked tables along ([#261](https://github.com/cseed-org/officer-dashboard/issues/261)) ([2de7947](https://github.com/cseed-org/officer-dashboard/commit/2de79472a2c59ee7ce3045fde580e5316483b4f6))
* **members:** remove, undo, delete and mark potential alums ([#245](https://github.com/cseed-org/officer-dashboard/issues/245)) ([391d519](https://github.com/cseed-org/officer-dashboard/commit/391d5197d1658eecdc0538805a3750cf3173ab9b))
* **members:** the Members page in Tidy, and a profile page for every person ([#253](https://github.com/cseed-org/officer-dashboard/issues/253)) ([fffb2d5](https://github.com/cseed-org/officer-dashboard/commit/fffb2d5a51f31a8ff572b4b9b6958597d783118b))
* **people:** match event guests to members and attendees ([#244](https://github.com/cseed-org/officer-dashboard/issues/244)) ([d0140ff](https://github.com/cseed-org/officer-dashboard/commit/d0140ff40e41d6c9be18e85e9a55be002aeaee0a))
* **people:** the Analytics tab ([#252](https://github.com/cseed-org/officer-dashboard/issues/252)) ([604a9f3](https://github.com/cseed-org/officer-dashboard/commit/604a9f3724e0c4ea1391883d7d615ced335212a9))
* **settings:** club link icons and welcome pictures ([#255](https://github.com/cseed-org/officer-dashboard/issues/255)) ([2171cc5](https://github.com/cseed-org/officer-dashboard/commit/2171cc5493ead17dfc5e5c2e9da9ca070ce8110b))
* **settings:** open Settings as a pop-up from a gear by your name ([#250](https://github.com/cseed-org/officer-dashboard/issues/250)) ([6fc16d8](https://github.com/cseed-org/officer-dashboard/commit/6fc16d8092d081757e132324d7519ea4ad6009d1))
* **settings:** tint the club link icons in their brand colour ([#257](https://github.com/cseed-org/officer-dashboard/issues/257)) ([7f9e321](https://github.com/cseed-org/officer-dashboard/commit/7f9e321da0be34018ea6c3ac47e250f74356a1c6))
* tidy Officers and External Contacts ([#249](https://github.com/cseed-org/officer-dashboard/issues/249)) ([dd31447](https://github.com/cseed-org/officer-dashboard/commit/dd314476982351881e3498bd345641fb32c38cf3))


### Bug Fixes

* **deps:** clear the Go, css-what and age 1.4 CI failures ([#242](https://github.com/cseed-org/officer-dashboard/issues/242)) ([efddd3e](https://github.com/cseed-org/officer-dashboard/commit/efddd3e537dd2a251032db81a1ab5c1f91129c88))
* **home:** show whole tile titles on phones ([#258](https://github.com/cseed-org/officer-dashboard/issues/258)) ([973c72a](https://github.com/cseed-org/officer-dashboard/commit/973c72a20f204a5624a4081ef161dbc28069558e))
* **settings:** Escape closes an open row menu; run the tour tests in CI ([#259](https://github.com/cseed-org/officer-dashboard/issues/259)) ([0999379](https://github.com/cseed-org/officer-dashboard/commit/099937911db7176a5f0aa3c543e68a0456c0196f))
* small faults and phone layouts before 1.0.0 ([#254](https://github.com/cseed-org/officer-dashboard/issues/254)) ([5037c3b](https://github.com/cseed-org/officer-dashboard/commit/5037c3bfed24d1186edd44c8b5f2194e0945898c))


### Documentation

* say why 1.0.0 follows 0.24.1 ([#260](https://github.com/cseed-org/officer-dashboard/issues/260)) ([fe113bd](https://github.com/cseed-org/officer-dashboard/commit/fe113bd56537a6aba198efdff00eb5c9cbcd4a72))

## [0.24.1](https://github.com/cseed-org/officer-dashboard/compare/v0.24.0...v0.24.1) (2026-12-08)


### Bug Fixes

* **calendar:** RSVP shows the saved answer; clearer Email invites / own CSEED calendar choice ([#240](https://github.com/cseed-org/officer-dashboard/issues/240)) ([e5f2158](https://github.com/cseed-org/officer-dashboard/commit/e5f21588050eecc881d4801b648e8ffb889a1ba6)), refs [#238](https://github.com/cseed-org/officer-dashboard/issues/238)
* **live:** order live typing updates around record membership ([#237](https://github.com/cseed-org/officer-dashboard/issues/237)) ([0cfe3b5](https://github.com/cseed-org/officer-dashboard/commit/0cfe3b5aab327bd9aa266f9b241b90bebaa7fbf1)), refs [#236](https://github.com/cseed-org/officer-dashboard/issues/236)

## [0.24.0](https://github.com/cseed-org/officer-dashboard/compare/v0.23.0...v0.24.0) (2026-12-07)


### Features

* **calendar:** Apple-style polish, full-day week and floating panels ([#232](https://github.com/cseed-org/officer-dashboard/issues/232)) ([ce9f1d2](https://github.com/cseed-org/officer-dashboard/commit/ce9f1d2da31a598d69104679e30e9d477ca0ee08)), refs [#231](https://github.com/cseed-org/officer-dashboard/issues/231)
* **events:** required host teams and an optional host officers dropdown ([#233](https://github.com/cseed-org/officer-dashboard/issues/233)) ([bf78e82](https://github.com/cseed-org/officer-dashboard/commit/bf78e8281003fb81eab74c507f645720fda141c4)), refs [#226](https://github.com/cseed-org/officer-dashboard/issues/226)
* **web:** Notion-style side panels that resize and open as full pages ([#228](https://github.com/cseed-org/officer-dashboard/issues/228)) ([b474a0b](https://github.com/cseed-org/officer-dashboard/commit/b474a0b4cd35e38921eb5c572f29e4fd66a92743)), refs [#227](https://github.com/cseed-org/officer-dashboard/issues/227)


### Bug Fixes

* **calendar:** import personal calendar copies Google accepts ([#225](https://github.com/cseed-org/officer-dashboard/issues/225)) ([7fdd3d7](https://github.com/cseed-org/officer-dashboard/commit/7fdd3d7462187eb16a3e2e59396646abfac144d1)), refs [#224](https://github.com/cseed-org/officer-dashboard/issues/224)
* **luma:** default to Luma Free when no plan was chosen ([#230](https://github.com/cseed-org/officer-dashboard/issues/230)) ([05c70ae](https://github.com/cseed-org/officer-dashboard/commit/05c70ae567ec972bf25a76477da4692babd1ebc7)), refs [#229](https://github.com/cseed-org/officer-dashboard/issues/229)


### Dependencies

* bump actions/setup-node ([#221](https://github.com/cseed-org/officer-dashboard/issues/221)) ([7e29aa0](https://github.com/cseed-org/officer-dashboard/commit/7e29aa0ba800ee4ed585bf74639c565ac853f853))
* bump node from `0042e17` to `c54438b` in /docker ([#220](https://github.com/cseed-org/officer-dashboard/issues/220)) ([53aea75](https://github.com/cseed-org/officer-dashboard/commit/53aea751e9032df18ac4446644aa090d30071a98))
* bump node from `0042e17` to `c54438b` in /server ([#219](https://github.com/cseed-org/officer-dashboard/issues/219)) ([41c244c](https://github.com/cseed-org/officer-dashboard/commit/41c244c6349847c39fd46731942c08e183e2d1ea))

## [0.23.0](https://github.com/cseed-org/officer-dashboard/compare/v0.22.0...v0.23.0) (2026-12-07)


### Features

* **calendar:** copy events into personal CSEED calendars ([#216](https://github.com/cseed-org/officer-dashboard/issues/216)) ([7754fad](https://github.com/cseed-org/officer-dashboard/commit/7754fad369d14dd25ac343e3c8fea49f6dcc0896)), refs [#211](https://github.com/cseed-org/officer-dashboard/issues/211)
* **calendar:** Ink and Paper calendar with a folding panel, event popover and chip editor ([#214](https://github.com/cseed-org/officer-dashboard/issues/214)) ([30d53f5](https://github.com/cseed-org/officer-dashboard/commit/30d53f5632b673f4b0d409eececda173241a9e0b)), refs [#205](https://github.com/cseed-org/officer-dashboard/issues/205)
* **editor:** Notion-style Markdown editor in every description field, with live typing ([#213](https://github.com/cseed-org/officer-dashboard/issues/213)) ([3682e39](https://github.com/cseed-org/officer-dashboard/commit/3682e39e08ed8d7be08af65e3095e198df18d27c)), refs [#207](https://github.com/cseed-org/officer-dashboard/issues/207)
* **events:** Luma Free and Plus templates, host teams, officers and a required lead ([#209](https://github.com/cseed-org/officer-dashboard/issues/209)) ([2d30c42](https://github.com/cseed-org/officer-dashboard/commit/2d30c424407df21f97470135f31637cc5ff071e8)), refs [#206](https://github.com/cseed-org/officer-dashboard/issues/206)


### Bug Fixes

* **calendar:** hide personal calendar mode until its live check passes ([#212](https://github.com/cseed-org/officer-dashboard/issues/212)) ([1ed9f27](https://github.com/cseed-org/officer-dashboard/commit/1ed9f274ae76b54202414e258c8e9daee7ac4616))
* **cloudflare:** read zone dataset settings as an object ([#210](https://github.com/cseed-org/officer-dashboard/issues/210)) ([b747130](https://github.com/cseed-org/officer-dashboard/commit/b747130aa396351c717b1805e37e507299a0c37f))

## [0.22.0](https://github.com/cseed-org/officer-dashboard/compare/v0.21.0...v0.22.0) (2026-12-07)


### Features

* **calendar:** let officers choose invites or a personal CSEED calendar ([#203](https://github.com/cseed-org/officer-dashboard/issues/203)) ([e28ab59](https://github.com/cseed-org/officer-dashboard/commit/e28ab593bfe2b4b131564210d8a006b0ee881b40))


### Bug Fixes

* **cloudflare:** show traffic analytics when the plan lacks security events ([#201](https://github.com/cseed-org/officer-dashboard/issues/201)) ([9192704](https://github.com/cseed-org/officer-dashboard/commit/9192704d419031939860e8db588f1b507efa775c))
* **drive:** alert stuck backups only after an upload attempt fails ([#199](https://github.com/cseed-org/officer-dashboard/issues/199)) ([7c10870](https://github.com/cseed-org/officer-dashboard/commit/7c10870b69161262f8f429fb2e7a2e1191353bac))

## [0.21.0](https://github.com/cseed-org/officer-dashboard/compare/v0.20.0...v0.21.0) (2026-12-07)


### Features

* **agents:** manage all agent connections in Settings ([#193](https://github.com/cseed-org/officer-dashboard/issues/193)) ([2cb7095](https://github.com/cseed-org/officer-dashboard/commit/2cb70958f5ba95fb90f163f1924667f0fc9ab469))
* **calendar:** org calendar invitations replace personal Google sync ([#197](https://github.com/cseed-org/officer-dashboard/issues/197)) ([a6f8122](https://github.com/cseed-org/officer-dashboard/commit/a6f8122c2154d433b82c080b071a8e69d5c3dffb))
* **discord:** make every notification toggleable ([#194](https://github.com/cseed-org/officer-dashboard/issues/194)) ([7f0438a](https://github.com/cseed-org/officer-dashboard/commit/7f0438adb53c1fca722e4a68297bbaebb8d2f09d))


### Bug Fixes

* **drive:** expose exact OAuth redirects and centralize Google setup ([#192](https://github.com/cseed-org/officer-dashboard/issues/192)) ([5d916a6](https://github.com/cseed-org/officer-dashboard/commit/5d916a6f4a9f01347252ea313301cc5362758d8b))
* **settings:** tidy the profile and officer form layout ([#195](https://github.com/cseed-org/officer-dashboard/issues/195)) ([030500a](https://github.com/cseed-org/officer-dashboard/commit/030500aedc323aff7a01aed38dec03da408cea43))

## [0.20.0](https://github.com/cseed-org/officer-dashboard/compare/v0.19.0...v0.20.0) (2026-12-05)


### Features

* reorganize Settings → Advanced into backup, Discord, Google, Cloudflare and install sections ([#183](https://github.com/cseed-org/officer-dashboard/issues/183)) ([43392b7](https://github.com/cseed-org/officer-dashboard/commit/43392b7412d14761ebd7ef05fb4dbca3870136ba))


### Bug Fixes

* keep the setup placeholder out of take-over and drop the expected revoke_user notice ([#182](https://github.com/cseed-org/officer-dashboard/issues/182)) ([9decd53](https://github.com/cseed-org/officer-dashboard/commit/9decd5357a1ec67c71bee530954ba3db6a77622b))

## [0.19.0](https://github.com/cseed-org/officer-dashboard/compare/v0.18.1...v0.19.0) (2026-12-05)


### Features

* add a report-only mode for Cloudflare Access verification ([#180](https://github.com/cseed-org/officer-dashboard/issues/180)) ([56b6460](https://github.com/cseed-org/officer-dashboard/commit/56b6460e7067d5c1931f2d1fd5a65391b73bf1a0))
* back up to Cloudflare daily and to Google Drive monthly by default ([#173](https://github.com/cseed-org/officer-dashboard/issues/173)) ([5a2d4e8](https://github.com/cseed-org/officer-dashboard/commit/5a2d4e8ddaccc331007877fa652dad4cd25286b4))
* choose which Discord messages the dashboard sends ([#179](https://github.com/cseed-org/officer-dashboard/issues/179)) ([aa9a40f](https://github.com/cseed-org/officer-dashboard/commit/aa9a40f008bebc2a32f0f80a5c9160ae476d0f04))
* rework Settings into collapsible sections and move Setup under Advanced ([#176](https://github.com/cseed-org/officer-dashboard/issues/176)) ([c7894f3](https://github.com/cseed-org/officer-dashboard/commit/c7894f3fc88110ce4f7435b40fc27d435a62f649))

## [0.18.1](https://github.com/cseed-org/officer-dashboard/compare/v0.18.0...v0.18.1) (2026-12-02)


### Bug Fixes

* detect unconfirmed Discord deliveries and explain invite DM refusals ([#169](https://github.com/cseed-org/officer-dashboard/issues/169)) ([0c62274](https://github.com/cseed-org/officer-dashboard/commit/0c62274a2a39cb254ff1d4239ff16b9e8cfe0d30))
* log why Access refuses assertions and accept the browser variants 0.18.0 refused ([#172](https://github.com/cseed-org/officer-dashboard/issues/172)) ([e69d321](https://github.com/cseed-org/officer-dashboard/commit/e69d3211f9cabe8398e70ed6af7d79caad50c185))
* shorten error and warning notices and mark them in red ([#171](https://github.com/cseed-org/officer-dashboard/issues/171)) ([8e6a45a](https://github.com/cseed-org/officer-dashboard/commit/8e6a45a21857e7027d11277c4925d02accf924a3))

## [0.18.0](https://github.com/cseed-org/officer-dashboard/compare/v0.17.0...v0.18.0) (2026-12-02)


### Features

* alert Discord when backups are read or a bad request reaches the store ([#162](https://github.com/cseed-org/officer-dashboard/issues/162)) ([096686f](https://github.com/cseed-org/officer-dashboard/commit/096686fc24744bb4cf95ace1fd5c1838bda3049d))
* manage team permissions in the dashboard ([#164](https://github.com/cseed-org/officer-dashboard/issues/164)) ([78fe954](https://github.com/cseed-org/officer-dashboard/commit/78fe95441ddaebb08a70b76277e1d049f48c758b))
* permissions granted to teams replace ranks ([#163](https://github.com/cseed-org/officer-dashboard/issues/163)) ([895f706](https://github.com/cseed-org/officer-dashboard/commit/895f7063153c9952686808ed3a93eb2139c876d2))


### Bug Fixes

* clear Discord alerts for backups and updates ([#159](https://github.com/cseed-org/officer-dashboard/issues/159)) ([7cd76c1](https://github.com/cseed-org/officer-dashboard/commit/7cd76c1e4b4af01808868f01fd9036d0b953d6ca))
* finish removing ranks from server messages and search ([#166](https://github.com/cseed-org/officer-dashboard/issues/166)) ([3fe3e21](https://github.com/cseed-org/officer-dashboard/commit/3fe3e21b38e22196fae73a056f35aa220b9858ef))
* flush kit terminal input before showing prompts ([#168](https://github.com/cseed-org/officer-dashboard/issues/168)) ([dc254fe](https://github.com/cseed-org/officer-dashboard/commit/dc254fe8a281ac12f671bef53b5ef6c78cc0256e))
* name who approves held sign-in changes and what install-units does ([#167](https://github.com/cseed-org/officer-dashboard/issues/167)) ([2dc2056](https://github.com/cseed-org/officer-dashboard/commit/2dc2056d1371f022df3366c63e6be9e7833af28f))
* verify recognises Cloudflare Access on the backup store ([#160](https://github.com/cseed-org/officer-dashboard/issues/160)) ([c2d0e3a](https://github.com/cseed-org/officer-dashboard/commit/c2d0e3a7d2c5d8966b4e36c064a1fd1a080c99b1))

## [0.17.0](https://github.com/cseed-org/officer-dashboard/compare/v0.16.1...v0.17.0) (2026-12-01)


### Features

* manage Discord and Google keys in the dashboard ([#149](https://github.com/cseed-org/officer-dashboard/issues/149)) ([46d9dde](https://github.com/cseed-org/officer-dashboard/commit/46d9ddeffdb7ee36c05fe238b5791dd7242ba3aa))
* redesign organization setup, onboarding and connections ([#156](https://github.com/cseed-org/officer-dashboard/issues/156)) ([d633c79](https://github.com/cseed-org/officer-dashboard/commit/d633c79d6001bc0843521996f458e1966330844a))
* require a sign-in email and sync it to Cloudflare Access ([#151](https://github.com/cseed-org/officer-dashboard/issues/151)) ([4de6034](https://github.com/cseed-org/officer-dashboard/commit/4de6034eca2dc854f6fc2d19026186196cb03d95))
* several teams per person, no preset team, design switch per team ([#150](https://github.com/cseed-org/officer-dashboard/issues/150)) ([01a2703](https://github.com/cseed-org/officer-dashboard/commit/01a2703a52550fe374e63b3abe332aa2012beb1b))


### Bug Fixes

* close design-team self-assignment and stale invite team writes ([#154](https://github.com/cseed-org/officer-dashboard/issues/154)) ([ca4ff50](https://github.com/cseed-org/officer-dashboard/commit/ca4ff5030402a10f22523614838f723362d6eba2))
* seal Google tokens with a host key and harden the managed secrets directory ([#153](https://github.com/cseed-org/officer-dashboard/issues/153)) ([b480cc4](https://github.com/cseed-org/officer-dashboard/commit/b480cc45264d7a075f2fde15cb1b94a0de53b63c))
* sealing key checks fail closed and are audited ([#155](https://github.com/cseed-org/officer-dashboard/issues/155)) ([7336e7f](https://github.com/cseed-org/officer-dashboard/commit/7336e7f7d661d9feea622eb9dcd499a2bad4dc45))

## [0.16.1](https://github.com/cseed-org/officer-dashboard/compare/v0.16.0...v0.16.1) (2026-12-01)


### Bug Fixes

* **docs:** correct the update page after the first real update, describe organization setup ([#147](https://github.com/cseed-org/officer-dashboard/issues/147)) ([50e6481](https://github.com/cseed-org/officer-dashboard/commit/50e64818e7800dc3a1ce482b64d8163285173157))

## [0.16.0](https://github.com/cseed-org/officer-dashboard/compare/v0.15.1...v0.16.0) (2026-12-01)


### Features

* organization setup and team management ([#145](https://github.com/cseed-org/officer-dashboard/issues/145)) ([853e42e](https://github.com/cseed-org/officer-dashboard/commit/853e42ec37409aec000ca76d13bf559e33d9a9ee))

## [0.15.1](https://github.com/cseed-org/officer-dashboard/compare/v0.15.0...v0.15.1) (2026-11-30)


### Dependencies

* bump the minor-and-patch group in /server with 2 updates ([#139](https://github.com/cseed-org/officer-dashboard/issues/139)) ([23ac531](https://github.com/cseed-org/officer-dashboard/commit/23ac5317fb20081f0e660147308c4e2e1cf1e8f8))

## 0.15.0 (2026-11-29)


### Features

* add read-only dashboard setup --dry-run ([#124](https://github.com/cseed-org/officer-dashboard/issues/124)) ([1c287bd](https://github.com/cseed-org/officer-dashboard/commit/1c287bd1816b9c4dc787ab05fb59d45b781777be))
* add the Cloudflare apply engine for tunnel, DNS, Access and rules ([#125](https://github.com/cseed-org/officer-dashboard/issues/125)) ([2c48008](https://github.com/cseed-org/officer-dashboard/commit/2c480086dc2cbc7b0d08f79046dd807585c61a29))
* let an owner take over access-sync emails the dashboard has no record of ([#135](https://github.com/cseed-org/officer-dashboard/issues/135)) ([f3b2a0f](https://github.com/cseed-org/officer-dashboard/commit/f3b2a0f4c6f4a629b41cbe0e0f93aa457f791e52))
* **setup:** add dashboard setup discord and the sign-in setup relay ([#128](https://github.com/cseed-org/officer-dashboard/issues/128)) ([e2fe578](https://github.com/cseed-org/officer-dashboard/commit/e2fe578e45ceb4e7127b060bc69e04f387bd5889))
* **setup:** add host files and the scripts/setup launcher ([#126](https://github.com/cseed-org/officer-dashboard/issues/126)) ([a0e9758](https://github.com/cseed-org/officer-dashboard/commit/a0e97580655a29544883f9ac1bbd436027b2cda3))
* **setup:** add scripts/setup export and import to move an install to another machine ([#131](https://github.com/cseed-org/officer-dashboard/issues/131)) ([5092f3e](https://github.com/cseed-org/officer-dashboard/commit/5092f3e26ded1dba277bf7c20bf3631f4f92d5f3))
* **setup:** add scripts/setup verify, setup-page steps and lead the docs with scripts/setup ([#134](https://github.com/cseed-org/officer-dashboard/issues/134)) ([263d39a](https://github.com/cseed-org/officer-dashboard/commit/263d39a9edda838b2978dfe0d228a95dbbee239b))
* **setup:** apply the Cloudflare plan from dashboard setup and scripts/setup apply ([#127](https://github.com/cseed-org/officer-dashboard/issues/127)) ([eb97336](https://github.com/cseed-org/officer-dashboard/commit/eb97336cf9c2715adfd89ab6296bd367de0d863f))
* **setup:** create the backup Worker, D1 and backup Access from dashboard setup ([#129](https://github.com/cseed-org/officer-dashboard/issues/129)) ([36b1460](https://github.com/cseed-org/officer-dashboard/commit/36b146092359c5fe4ac80492d9bd7443c8a35487))
* **setup:** give the admin the recovery kit and write the backup age recipient ([#133](https://github.com/cseed-org/officer-dashboard/issues/133)) ([e19d7c0](https://github.com/cseed-org/officer-dashboard/commit/e19d7c02358b4e040adba0a5e165d7aee71668fe))
* store a Cloudflare sign-in email for officers and invites ([#130](https://github.com/cseed-org/officer-dashboard/issues/130)) ([382392f](https://github.com/cseed-org/officer-dashboard/commit/382392f8f65fd2a45aa2b4a75c03df8ff7a953ff))
* sync officers' Cloudflare sign-in emails to the dashboard's own Access group ([#132](https://github.com/cseed-org/officer-dashboard/issues/132)) ([ac1a1da](https://github.com/cseed-org/officer-dashboard/commit/ac1a1dae5f08789c732cdaaafde59d24bea52606))


### Bug Fixes

* support independent dashboard install paths and images ([#119](https://github.com/cseed-org/officer-dashboard/issues/119)) ([1f90b1e](https://github.com/cseed-org/officer-dashboard/commit/1f90b1ead7bc610ed04d02901efbdbed1ba67e74))


### Dependencies

* bump node from 24-bookworm-slim to 26-bookworm-slim in /docker ([#120](https://github.com/cseed-org/officer-dashboard/issues/120)) ([34b00cb](https://github.com/cseed-org/officer-dashboard/commit/34b00cbb3be5b9ca09b7a4b38d15f0d9834fdc6d))
* bump node from 24-bookworm-slim to 26-bookworm-slim in /server ([#121](https://github.com/cseed-org/officer-dashboard/issues/121)) ([cd4d216](https://github.com/cseed-org/officer-dashboard/commit/cd4d216b759e7a4846bfbe3b33fcb375d2168bec))
* bump the minor-and-patch group with 2 updates ([#123](https://github.com/cseed-org/officer-dashboard/issues/123)) ([651dab7](https://github.com/cseed-org/officer-dashboard/commit/651dab7db26f595b5507f3795869b259c79274d9))
