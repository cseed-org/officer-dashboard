-- Extend the release's sample club. All references are local. Provider records
-- are inert history, with no working credentials or delivery destinations.
UPDATE events SET luma_id=NULL,luma_url=NULL WHERE id='event-hack-night';
INSERT INTO luma_links(event_id,luma_event_id) VALUES('event-kickoff','evt-kickoff26');
INSERT INTO luma_status(event_id,registered,capacity,registration) VALUES('event-kickoff',64,100,'open');
INSERT INTO luma_guests(event_id,guest_id,email,status,updated_at)
 VALUES('event-kickoff','guest','guest@example.invalid','approved',1);
INSERT INTO luma_milestones VALUES('event-kickoff','half_full',1);
INSERT INTO luma_webhook_events VALUES('notice','event.updated','event-kickoff',unixepoch()*1000,'ignored');
INSERT INTO event_luma_hosts(event_id,host_id,email) VALUES('event-kickoff','host','host@example.invalid');
INSERT INTO erased_hosts VALUES('event-kickoff','former-host');
INSERT INTO erased_guests VALUES('former-guest');
INSERT INTO event_covers VALUES('event-kickoff','image/png',X'89504E4700FF','cover.png',1);
INSERT INTO import_batches(id,event_id,source,kind,status,created_by,created_at)
 VALUES('batch','event-kickoff','csv','luma_guests','applied','user-leadership',1);
INSERT INTO event_holds(id,kind,event_id,incoming_luma_id,incoming_name,incoming_starts_at,created_at)
 VALUES('hold','reflections','event-kickoff','incoming','Kickoff','2026-09-18T18:00:00Z',1);
INSERT INTO event_hold_candidates VALUES('hold','event-hack-night');
INSERT INTO event_guest_addresses(guest_row_id,event_id,email,former)
 SELECT id,event_id,'old@example.invalid',1 FROM event_guests WHERE event_id='event-kickoff' ORDER BY id LIMIT 1;
INSERT INTO guests_apart SELECT guest_row_id FROM event_guest_addresses WHERE email='old@example.invalid';
INSERT INTO contact_events SELECT id,'event-kickoff' FROM contacts ORDER BY id LIMIT 1;
INSERT INTO contact_outreach(id,contact_id,officer_id,date,channel,outcome,created_at)
 SELECT 'visit',contact_id,'user-leadership','2026-09-01','in_person','confirmed',1 FROM contact_events LIMIT 1;

-- Officers, members and their history.
INSERT INTO users(id,discord_id,name,active) VALUES('retired','retired','Former officer',0);
INSERT INTO former_officers VALUES('retired',1,'user-leadership','["team-events"]');
INSERT INTO user_prefs(user_id,widget_layout,updated_at) VALUES('user-leadership','[]',1);
INSERT INTO owner_access_emails VALUES('user-leadership','owner@example.invalid');
INSERT INTO access_sync_members(email,state,changed_at) VALUES('alpha@example.invalid','added',1);
INSERT INTO access_sync_revocations(email,queued_at) VALUES('former@example.invalid',1);
INSERT INTO members_mirror(person_id,first_name,last_name,join_date,has_been_officer,record_json)
 VALUES('member','Sample','Member','2026-01-01',1,'{}');
INSERT INTO members_submissions_mirror VALUES('form','member','{}','2026-01-01');
INSERT INTO member_emails VALUES('member@example.invalid','member','user-leadership',1);
INSERT INTO member_flags(person_id,note) VALUES('member','follow up');
INSERT INTO member_status(person_id,state,removed_at,undo_until,snapshot_json) VALUES('gone','expired',1,2,'{}');
INSERT INTO member_merges(id,kept_id,extra_id,state,started_at,undo_until,plan_json,local_json)
 VALUES('merge','member','extra','merged',unixepoch()*1000,(unixepoch()+86400)*1000,'{}','{}');
INSERT INTO merged_members VALUES('extra','2026-01-02','member','2026-01-01','merge',2,'{}');
INSERT INTO officer_links(user_id,person_id,join_date,linked_by,linked_at,revision)
 VALUES('retired','member','2026-01-01','user-leadership',1,'v1');
INSERT INTO duplicate_dismissals VALUES('dismiss','officer_member','user-leadership','member','name','user-leadership',1);
INSERT INTO match_reviews(id,email,guest_name,candidate_person_id,batch_id,created_at)
 VALUES('review','guest@example.invalid','Guest','member','batch',1);

-- Sent deliveries and deferred work. No calendar service is configured.
INSERT INTO calendar_deliveries(event_id,user_id,destination,mode,status,updated_at)
 VALUES('event-kickoff','user-leadership','owner@example.invalid','ics','sent',1);
INSERT INTO calendar_emails(id,user_id,email) VALUES('address','user-leadership','owner@example.invalid');
INSERT INTO calendar_outbox(kind,event_id,next_attempt_at,created_at) VALUES('sync','event-kickoff',4102444800000,1);
INSERT INTO calendar_widget_settings VALUES('user-leadership','{}',1);
INSERT INTO officer_calendars(user_id,state,google_calendar_id) VALUES('retired','offboarded','calendar');
INSERT INTO org_cal_events(id,calendar_key,title,starts_at,ends_at,source_kind,source_id,created_at,updated_at)
 SELECT 'guest-event','events',name,starts_at,ends_at,'event',id,created_at,updated_at FROM events WHERE id='event-kickoff';
INSERT INTO org_cal_invitees(event_id,kind,ref) VALUES('guest-event','email','guest@example.invalid');
INSERT INTO org_cal_guest_changes(event_id,user_id,old_address,revision) VALUES('guest-event','retired','old@example.invalid',1);
INSERT INTO org_cal_outbox(event_id,revision,next_attempt_at) VALUES('guest-event',1,4102444800000);
INSERT INTO org_cal_overrides VALUES('events','override','series','2026-09-18T18:00:00Z','{}');
INSERT INTO org_cal_sync_state VALUES('events','unused');
INSERT INTO org_cal_copies VALUES('guest-event','','retired','calendar','copy','unused');
INSERT INTO org_cal_channels(calendar_ref,channel_id,resource_id,token_hash,address,expires_at,created_at)
 VALUES('events','channel','resource','unused','https://example.invalid',4102444800000,1);
INSERT INTO org_cal_old_channels VALUES('prior','events','resource','unused',4102444800000);
INSERT INTO programs(id,track_id,name,weekday,start_time,duration_min,starts_on,ends_on,created_at,updated_at)
 SELECT 'workshop',id,'Workshop',1,'12:00',60,'2026-01-01','2026-03-31',1,1 FROM program_tracks ORDER BY id LIMIT 1;
INSERT INTO program_exceptions(program_id,on_date,kind) VALUES('workshop','2026-01-05','skip');

-- Authentication and integration state. Only placeholders, never usable tokens.
INSERT INTO sessions(id,user_id,expires_at) VALUES('sample-session','user-leadership',4102444800000);
INSERT INTO buildspace_launchpad_sessions(id,account_id,expires_at,created_at)
 SELECT 'sample-builder',id,4102444800000,1 FROM buildspace_launchpad_accounts WHERE status='active' ORDER BY id LIMIT 1;
INSERT INTO oauth_clients VALUES('client','Sample','["https://example.invalid"]',1);
INSERT INTO oauth_grants(id,client_id,user_id,access_hash,access_expires_at,refresh_hash,refresh_expires_at,created_at)
 VALUES('grant','client','user-leadership','unused',4102444800000,'unused',4102444800000,1);
INSERT INTO oauth_codes(code_hash,client_id,user_id,redirect_uri,code_challenge,expires_at)
 VALUES('unused','client','user-leadership','https://example.invalid','unused',4102444800000);
INSERT INTO oauth_refresh_history VALUES('prior','grant',1);
INSERT INTO token_sealing_key_check VALUES(1,'unused',1);
-- Personal grants with no subject retire immediately. Keep one distinct
-- account in the normal retry window while the Google client is disabled.
INSERT INTO google_calendar_tokens(user_id,account_sub,sealed_refresh_token,connected_at,oauth_client_id)
 VALUES('retired','personal','unused',1,'client');
INSERT INTO audit_log(id,action,entity_type,entity_id)
 VALUES('retirement','calendar.google_retire_failed','user','retired');
INSERT INTO org_google_account VALUES(1,'sample','org@example.invalid','unused','unused',1,'user-leadership','client');
INSERT INTO drive_google_account(id,connected_by,revoked_at,oauth_client_id) VALUES(1,'user-leadership',2,'client');
INSERT INTO drive_export_state VALUES('sample.csv','file','unused',1);
INSERT INTO cloudflare_snapshots VALUES('visits','2026-01-01','{}',1);
INSERT INTO cloudflare_sync_state(kind,last_success) VALUES('visits',1);

-- Files and settings.
INSERT INTO request_counters VALUES(2027,100);
INSERT INTO local_receipt_files VALUES('receipt','application/pdf',X'2500FF');
INSERT INTO attachments(id,request_id,kind,filename,mime_type,size_bytes,storage,storage_key,uploaded_by)
 VALUES('file','req-0004','receipt','receipt.pdf','application/pdf',3,'local','receipt','user-leadership');
INSERT INTO design_request_files(id,request_id,kind,filename,mime_type,size_bytes,storage,storage_key,uploaded_by,created_at)
 VALUES('design','design-hack-poster','reference','ref.png','image/png',3,'local','ref','user-leadership',1);
INSERT INTO welcome_pictures VALUES('welcome',1,'Sample','image/jpeg',1,1,X'FFD8FFD9',1);
INSERT INTO club_link_icons(link,icon,updated_at) VALUES('website','globe',1);
INSERT INTO backup_settings VALUES(1,'daily',3,'off');
INSERT INTO discord_message_settings VALUES('sample',0);

-- Group invites, meeting notes and the two bots. The group is over, the notes
-- are shared and the alert is sent, so nothing here is due when the server starts.
INSERT INTO invite_groups(id,created_by,token_hash,expires_at,created_at,ended_at,end_reason)
 VALUES('group','user-leadership','unused',3,1,2,'turned_off');
INSERT INTO invite_group_subteams VALUES('group','team-events');
INSERT INTO invite_group_people(id,group_id,created_at,joined_at,user_id) VALUES('joined','group',1,2,'retired');
INSERT INTO dobby_requests VALUES('user-leadership','request','unused','event-kickoff',4102444800000);
INSERT INTO purchase_request_token_creators VALUES('req-0004','user-leadership');
INSERT INTO discord_bot_settings VALUES(1,1,'{}',1,'user-leadership');
INSERT INTO discord_bot_report VALUES(1,'{}',1);
INSERT INTO bot_status(bot,token_id,version,started_at,checks_json,last_seen_at,alerted_at)
 SELECT 'dobby',id,'1.0.0',1,'[]',1,2 FROM service_tokens ORDER BY id LIMIT 1;
INSERT INTO member_discord VALUES('100000000000000001','member','sample');
INSERT INTO meeting_notes(id,title,starts_at,ends_at,kind,recorder_id,event_id,summary,gaps,status,created_at,updated_at,updated_by)
 VALUES('meeting','Weekly meeting',1,2,'in_person','user-leadership','event-kickoff','Sample','["Sound"]','shared',1,1,'user-leadership');
INSERT INTO meeting_note_attendees VALUES('meeting','user-leadership');
INSERT INTO meeting_note_items(id,meeting_id,position,kind,certainty,text,owner,due,done)
 VALUES('item','meeting',0,'task','decided','Book a room','Sam','Friday',1);
INSERT INTO meeting_note_item_events VALUES('item','event-kickoff');
INSERT INTO meeting_note_item_projects SELECT 'item',id FROM buildspace_launchpad_projects ORDER BY id LIMIT 1;
INSERT INTO meeting_note_parts VALUES('meeting','event-kickoff','unused',1);
