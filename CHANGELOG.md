# Changelog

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
