# CLAUDE.md — rdesktop

Client desktop natif (Linux / Windows / macOS) pour la messagerie **Carbonio**
(Zextras, dérivé de Zimbra). Go + Fyne v2 + SQLite.

Langue : échanges, commentaires de code, messages de commit et README **en français**.
Identifiants Go (types, fonctions, variables) en anglais.

## Commandes

```bash
go run ./cmd/rdesktop                                 # lancer en dev
go build -ldflags="-s -w" -o rdesktop ./cmd/rdesktop  # binaire de release
go vet ./... && go test ./...                         # doit passer avant tout commit
gofmt -l .                                            # doit ne rien afficher
```

Données locales : `os.UserConfigDir()/rdesktop/` (`~/.config/rdesktop/` sous Linux), voir « Multi-comptes ».
Paquets Ubuntu pour compiler : `gcc libgl1-mesa-dev libxcursor-dev libxrandr-dev libxinerama-dev libxi-dev libxxf86vm-dev`.

## Contraintes non négociables

- **Pas de WebView ni de navigateur embarqué.** Toute l'UI est en Fyne.
- **Binaire autonome** : aucune DLL ni .so à installer chez l'utilisateur.
  SQLite = `github.com/ncruces/go-sqlite3` (SQLite traduit en Go, sans cgo, chiffrement du fichier par sa VFS
  `adiantum`) ; **jamais** un pilote cgo (`mattn/go-sqlite3`, SQLCipher…).
- **Dépendances** : seules `fyne.io/fyne/v2`, `github.com/ncruces/go-sqlite3` et `github.com/RaoH37/gosoap/v2`
  sont autorisées (plus les dépendances qu'elles tirent : `ncruces/go-sqlite3-wasm`, `ncruces/julianday`,
  `lukechampine.com/adiantum`, `golang.org/x/crypto`, `x/sys`… validées par l'utilisateur).
  Dépendances directes validées pour le trousseau (`internal/keystore`) : `github.com/godbus/dbus/v5`
  (Secret Service sous Linux) et `golang.org/x/sys` (DPAPI sous Windows).
  **Demander avant d'en ajouter une**, même petite, même `golang.org/x/...`.
  Expliquer pourquoi la stdlib ne suffit pas.
- **Synchronisation en pur SOAP + REST** : pas d'IMAP. **Pas d'appels du mode conversation**
  (`GetConvRequest`, `ConvActionRequest`, `types=conversation`) : tout se fait par message.
- **Aucune dépendance à une option payante de Carbonio.** En particulier, pas de `SyncRequest` :
  elle exige l'option mobile ActiveSync. Avant d'utiliser un nouvel appel, vérifier qu'il est
  disponible sur un compte sans option.
- Ne pas installer de paquets système sans demander.
- Ne pas committer ni pousser sans demande explicite.

## Architecture

```
cmd/rdesktop/      point d'entrée : ouvre account.Service, lance l'UI
internal/vault/    chiffrement : KDF, DEK, clé de la base du compte (DatabaseKey), fichiers chiffrés par blocs
internal/store/    SQLite : app.db (comptes, en clair) et account.db (un par compte, fichier chiffré par la clé
                   reçue) ; seul package qui parle SQL
internal/carbonio/ adaptateur au-dessus de gosoap : seul package qui importe gosoap ;
                   traduit les fautes SOAP en erreurs de l'appli (ErrBadCredentials, ErrUnreachable…)
internal/account/  orchestration : création, déverrouillage, connexion, changement de mot de passe, suppression
internal/sync/     moteur de synchronisation (envoi des actions, puis lecture) ; chiffre les .eml, convertit les en-têtes (codec.go),
                   les relit pour l'UI ; package nommé "sync" : l'importer avec un alias (appsync)
internal/message/  lecture d'un .eml (MIME, stdlib uniquement) : en-têtes, texte, pièces jointes
internal/ui/       Fyne uniquement ; ne fait jamais d'appel réseau ni de SQL
internal/applog/   journal (log/slog) : fichier tournant, catégories d'erreurs, sortie des plantages
internal/keystore/ trousseau du système (Secret Service / DPAPI / Keychain) : clé d'appareil de « Se souvenir de moi »
```

Dépendances : `ui` → `account` → `sync` → `store`, `vault`, `carbonio` (types seulement : le moteur passe par
l'interface `sync.Remote`, implémentée par `carbonio.Mailbox`), et `account` → `message`.
`account` → `keystore` (`Service.Keys`, nil = indisponible).
`store`, `vault`, `message`, `keystore` et `applog` ne dépendent de rien d'interne ; `carbonio`, `sync` et `account`
utilisent `applog` (logger injecté : `Service.Log`, `Engine.Log` ; nil = rien n'est écrit).
L'UI lit **toujours** depuis la base locale. Le réseau n'alimente que la base.

### Multi-comptes et données sur disque

```
<os.UserConfigDir()>/rdesktop/
  app.db                           comptes : email, URL SOAP, dossier des mails, paramètres KDF, DEK chiffrée,
                                   DEK enveloppée par la clé d'appareil (device_key, si « Se souvenir de moi ») ;
                                   préférences d'interface en clair (ui_theme, ui_font, ui_text_size)
  rdesktop.log, rdesktop.log.1     journal (5 Mio puis génération suivante) ; crash.log : piles des plantages
  accounts/<id>/account.db         base du compte, fichier chiffré (préférences, sync_queue, dossiers, messages,
                                   index plein texte, tags, recherches, secrets : token Carbonio si mémorisé,
                                   outgoing : boîte d'envoi)
  keystore/*.dpapi                 Windows seulement : clés d'appareil protégées par DPAPI
  accounts/<id>/soap-debug.log     trace SOAP, seulement en mode debug du compte (données personnelles en clair)
  accounts/<id>/mail/              .eml chiffrés (ou <dossier choisi par l'utilisateur>/<id>) ;
                                   mail/outbox/*.att : pièces jointes des messages à envoyer, chiffrées
```

- Au lancement : aucun compte → formulaire de création, sinon sélection du compte et saisie du mot de passe ;
  le premier compte (dernier utilisé) s'ouvre sans mot de passe s'il est mémorisé (`controller.launching`).
- Création : les identifiants sont vérifiés en ligne. En cas d'échec, rien ne reste sur le disque.
  L'utilisateur ne saisit que le nom du serveur (proposé d'après le domaine de l'email) ;
  `account.SOAPURLForServer` construit `https://<serveur>/service/soap` (toujours https, chemin saisi ignoré).
- Suppression : supprime seulement les dossiers nommés `<id>`, jamais le dossier choisi par l'utilisateur.

### Chiffrement (décisions de l'utilisateur, à ne pas remettre en cause sans lui)

- **Le mot de passe Carbonio n'est jamais stocké.** Par défaut il est demandé à chaque lancement :
  PBKDF2-SHA256 (600 000 itérations) → KEK → déchiffre la DEK du compte. Ça permet d'ouvrir hors ligne.
  Le mot de passe reste en mémoire dans `account.Session` pour se reconnecter.
- **« Se souvenir de moi sur cet ordinateur »** (case à cocher, décochée par défaut : connexion, création,
  Propriétés du compte ; masquée sans trousseau) : une **clé d'appareil** aléatoire (32 octets, `vault.NewDeviceKey`)
  est rangée dans le trousseau du système (`internal/keystore` : Secret Service par D-Bus sous Linux, DPAPI sous
  Windows, commande `security` sous macOS ; entrée `account:<id>`) ; la DEK enveloppée par cette clé
  (`vault.WrapForDevice`, aad `rdesktop/dek-device:<id>`) va dans `accounts.device_key` d'app.db ; le token
  Carbonio (et son expiration) dans la table `secrets` d'account.db (`carbonio_token`), réécrit à chaque connexion.
  Ouverture : `Service.UnlockRemembered` (`ErrNotRemembered` → écran du mot de passe) ; sans token valide,
  `Connect` renvoie `ErrNeedPassword` sans appel réseau : le compte reste hors ligne et l'UI demande le mot de
  passe (`askNewPassword`, `Session.UpdatePassword`). `Session.Remember`/`Forget` ; supprimer le compte efface
  l'entrée du trousseau. Tests du vrai trousseau : `RDESKTOP_KEYSTORE_TEST=1 go test ./internal/keystore`.
- **On chiffre les fichiers, pas les colonnes** :
  - `account.db` : **un fichier par compte, chiffré en entier** (pages et journal WAL) par la VFS `adiantum`
    de ncruces/go-sqlite3, clé `vault.DatabaseKey()` = HKDF(DEK, `"rdesktop/account.db"`) passée en
    `PRAGMA hexkey` (`store.OpenMailbox(path, key)`). À l'intérieur, tout est en clair : requêtes SQL et
    index plein texte FTS5 pour la recherche. Mauvaise clé : `store.ErrWrongKey`.
    Limites d'Adiantum (connues, acceptées) : chiffrement déterministe par bloc, pas de détection
    d'altération ; les fichiers temporaires restent en mémoire (`temp_store = memory`).
  - `.eml` : `vault.NewWriter`/`NewReader`, AES-GCM par blocs de 64 Kio, une clé HKDF par fichier,
    lié au message par l'aad `eml:<id>`.
  - `app.db` reste en clair : email, URL, paramètres KDF, DEK enveloppée, préférences d'interface
    (affichés avant déverrouillage).
- Une base de compte en clair (format d'avant cette refonte) est supprimée et recréée au déverrouillage
  (`store.IsPlaintextDB`, `store.RemoveDB`) ; la synchronisation la remplit de nouveau.
- Mot de passe changé sur le serveur :
  - compte ouvert avec l'ancien → `Session.UpdatePassword(nouveau)` ;
  - nouveau tapé au lancement → `Service.Rekey(ancien, nouveau)`.
  La DEK est re-protégée, les données sont conservées.
- Téléchargement : en-têtes de **tous** les mails, contenu (`.eml`) des **N derniers jours**
  (préférence `body_days` de account.db, 30 par défaut), le reste à la demande.
- **2FA : reportée volontairement.** La connexion actuelle ne prend que email + mot de passe + URL SOAP.
  `carbonio.ErrNoToken` signale le cas.

### Principe offline-first

1. L'UI affiche les données de SQLite, jamais directement les réponses serveur.
2. Une action utilisateur (lire, déplacer, marquer, supprimer, envoyer) :
   - modifie immédiatement la base locale (réponse instantanée) ;
   - ajoute une entrée dans `sync_queue` (outbox) ;
   les deux dans une transaction (`store.QueueMessageAction`), puis `Session.SyncNow`.
   Faits : lu/non lu (aussi à l'ouverture), suivi, déplacer, corbeille, suppression définitive
   (`Session.MarkRead`, `SetFlagged`, `Move`, `Trash`, `DeletePermanently`), sur les messages sélectionnés.
   « Supprimer » : à la corbeille, ou définitivement (avec confirmation) si le message y est déjà ou si la préférence
   `direct_delete` du compte est active (Fichier > « Propriétés du compte… », `Session.SetDirectDelete` ; défaut :
   corbeille) ; glisser sur la corbeille la met toujours à la corbeille.
   Flèches haut/bas : message précédent/suivant (Maj : étend la sélection ; `homeScreen.moveSelection`).
   Touche Suppr (et Retour arrière sous macOS) = bouton « Supprimer » (`controller.typedKey`, par
   `Canvas.SetOnTypedKey` : seulement quand aucun champ n'a le focus et qu'aucune popin n'est ouverte).
   Clic droit sur un message (`messageRow.TappedSecondary` → `homeScreen.messageMenu`, `messageActions.menu`) :
   Répondre, Répondre à tous, Faire suivre, Marquer comme lu/non lu, Suivre/Ne plus suivre, Supprimer, Afficher la source ; un message hors
   de la sélection devient la sélection, le menu agit comme la barre d'actions (réponse, transfert, source : un seul).
   Sélection multiple (Ctrl/Cmd+clic, Maj+clic) tenue par `msgSelection` (`internal/ui/selection.go`),
   pas par `widget.List` (sélection simple) : les lignes reçoivent les clics et lisent les touches
   (`desktop.Driver.CurrentKeyModifiers`). Déplacer : glisser-déposer sur un dossier
   de l'arbre (`message_drag.go` ; une ligne sélectionnée emporte la sélection ; vers la corbeille : `Trash` ;
   un dossier replié survolé 2 s se déplie, par minuteur : le glisser n'envoie rien quand la souris est immobile).
   Tant qu'un message a une action `pending`/`sending`, la lecture ne le recrée, ne le modifie ni ne le supprime.
   Couleur d'un dossier (`Session.SetFolderColor`, vue du dossier ouverte par double-clic) : même principe
   (`store.QueueFolderColor`, entité `folder`, une seule action en attente par dossier) ; la couleur n'est pas
   copiée dans la file : l'envoi relit `folders.color` ; tant qu'elle est en attente, la lecture la garde.
   **Exception, en ligne seulement** : création d'un sous-dossier (clic droit sur un dossier, `Session.CreateFolder`
   → `Engine.CreateFolder`, `CreateFolderRequest`) ; pas d'ID provisoire hors ligne, le dossier est inséré en base
   dès la réponse du serveur (`store.UpsertFolder`). Hors ligne : `account.ErrNeedsServer`.
   De même pour la création d'un tag (clic droit sur le titre « Tags » sous l'arbre, `Session.CreateTag`
   → `Engine.CreateTag`, `CreateTagRequest`, `store.UpsertTag`).
   Modifier (nom, couleur) ou supprimer un tag (clic droit sur un tag, `Session.UpdateTag`, `DeleteTag`) : offline-first
   (`store.QueueTagUpdate`/`QueueTagDelete`, entité `tag`, ops `rename`/`color`/`delete`, `TagActionRequest`) ;
   nom et couleur relus dans `tags` à l'envoi ; en attente, la lecture garde nom et couleur locaux et ne recrée
   pas un tag supprimé. Un nom déjà pris localement est refusé avant la mise en file.
   Clic sur un tag : la liste montre ses messages, tous dossiers confondus sauf corbeille et spam
   (`Session.TagHeaders` → `store.ListTaggedMessages`, ID de tags en clair dans `messages.tags`).
   Paramétrage de tri d'un dossier (vue du dossier) : date (récents/anciens d'abord), non lus et « je suis dans À »
   en premier (`account.FolderSort`, préférence locale `sort:<id dossier>` d'account.db, jamais envoyée au serveur) ;
   appliqué en mémoire après lecture par `Session.Headers` (`account.SortHeaders`) ; « je » = l'adresse du
   compte seulement (pas encore les alias ni les identités de `GetInfoRequest`). Pas de tri sur Cc (voir ci-dessous).
   Recherche (section « Recherche » sous l'arbre ; bouton « + » du titre → popin `screen_search.go`) : **locale, sans le serveur** (Carbonio a
   retiré les recherches enregistrées) ; une requête SQL (`Session.Search` → `sync.SearchHeaders` →
   `Criteria.Query` → `store.SearchMessages`) : textes par l'index FTS5 `messages_fts` (objet, expéditeur,
   destinataires dont Cc lus dans le .eml, extrait ; casse et accents ignorés ; chaque mot cherché en début de mot,
   `"mot"*`, jamais interprété comme syntaxe FTS5), filtres par colonnes (dossiers, tag, dates, drapeaux) ;
   en-têtes seulement, pas le contenu des .eml (plein texte des .eml et pièces jointes : plus tard) ;
   tous les dossiers hors corbeille et spam par défaut. Recherches enregistrées : table `saved_searches`
   (critères en JSON), `Session.SaveSearch`/`DeleteSearch`, jamais en file
   d'envoi. La popin est gardée entre deux ouvertures (Fermer ne vide pas le formulaire) ; Entrée dans un champ : Rechercher.
   **Rédaction et envoi** (bouton « Nouveau message » en haut de la colonne des dossiers ; Répondre, Répondre à tous,
   Faire suivre : boutons de la barre d'actions et menu du clic droit, un seul message sélectionné) : fenêtre à part (`screen_compose.go`,
   `controller.openComposer`, fermées avec la session) ; De (adresse du compte, pas encore les identités), À, Cc,
   Cci (`account.ParseAddresses`/`FormatAddresses`), Objet, texte brut (pas de HTML), pièces jointes (« Joindre un
   fichier… » ou fichiers glissés sur la fenêtre). Ctrl+Entrée (Cmd sous macOS) envoie (`composeEntry` : le champ
   qui a le focus reçoit les raccourcis avant la fenêtre). Fermer avec du contenu : confirmation (pas encore de
   brouillons). Réponse (`account.ReplyCompose`) : Reply-To sinon expéditeur, « à tous » ajoute À et Cc en copie
   sauf l'adresse du compte, texte cité « > » ; transfert (`ForwardCompose`) : en-têtes et texte dans le corps,
   pièces jointes reprises (sauf images intégrées) ; contenu absent hors ligne : réponse sans citation
   (`HeaderMessage`), transfert impossible.
   Offline-first : `Session.Send` copie les pièces jointes (chiffrées, `sync.SaveOutFile`, aad `out:<fichier>`)
   et met le message dans la table `outgoing` (JSON de `sync.Draft`) + une action `sync_queue` (entité
   `outgoing`, op `send`), puis `SyncNow`. Sous le bouton, état de la boîte d'envoi (en attente, non envoyés).
   Refus définitif (adresse refusée, trop gros…) : le message reste dans la boîte d'envoi en erreur
   (`Result.Unsent`) et sa fenêtre se rouvre avec la raison ; « Envoyer » le remplace (`Compose.Replace`),
   « Abandonner » le supprime (`Session.DiscardOutgoing`), « Garder pour plus tard » le laisse (rouvert au
   lancement suivant ou par un clic sur l'état de la boîte d'envoi).
3. Le moteur de sync (`internal/sync`, lancé par `Session.StartSync`, une passe toutes les N min,
   1 min après une erreur, ou sur `Session.SyncNow`) ; N = préférence `sync_interval` du compte
   (5 par défaut, 1 à 1440, Fichier > « Propriétés du compte… », `Session.SetSyncInterval`,
   appliquée à l'attente en cours sans lancer de passe) :
   - **fait (écriture)**, au début de chaque passe — détail en tête de `internal/sync/outbox.go` :
     un `MsgActionRequest` (ou `FolderActionRequest` `op=color`) par action, dans l'ordre ; connexion impossible → arrêt, l'action reste `pending` ;
     faute passagère (`service.FAILURE`…) → nouvel essai (backoff 1, 2, 4… min), abandon après `MaxAttempts` ;
     refus définitif → `status = error`, `synced_modseq = 0` des dossiers concernés : la lecture qui suit
     rétablit l'état du serveur, et `Result.Rejected` fait prévenir l'utilisateur. `sending` repasse `pending` au lancement ;
     `nei` (ID introuvables) dans la réponse = `ErrNotFound` ; une suppression déjà faite compte comme réussie.
   - **fait (lecture)**, sans `SyncRequest` — détail en tête de `internal/sync/engine.go` :
     - `GetFolderRequest` remplace la liste locale des dossiers (table `folders`),
       puis `GetTagRequest` celle des tags (table `tags`) ;
     - dossiers dont `i4ms` ≠ `synced_modseq` ou dont le nombre local ≠ `n` :
       `SearchRequest` `inid:"<id>" modseq:>N` (mode MODSEQ ; parcours complet la première fois) ;
     - **ensuite seulement** (sinon un déplacement passe pour une suppression) : si le nombre local ≠ `n`,
       liste des ID (mode IDS) et suppression locale des absents ; s'il en manque, parcours complet ;
     - `synced_modseq` = `i4ms` lu au début de la passe ;
     - destinataires : sans `fetch`, la recherche ne renvoie que l'expéditeur ; `fetch=all` + `max=1` ajoute « À »
       (adresses `e`, repli sur l'en-tête brut `_attrs`). **Carbonio ne renvoie jamais Cc dans une recherche**
       (`GetMsgRequest` le donne, non utilisé : un appel par message) : Cc lus dans le `.eml` à son téléchargement
       (et une fois pour les `.eml` déjà présents), colonne `messages.cc` (JSON), que la lecture des en-têtes ne
       touche pas (remise à NULL si la révision change) ;
     - `.eml` des `body_days` derniers jours : REST en flux → fichier temporaire chiffré → renommage ;
     - token refusé (`carbonio.ErrAuthExpired`) : reconnexion avec le mot de passe en mémoire, un seul nouvel essai ;
       mot de passe refusé : plus aucune tentative avant `UpdatePassword` (ne pas bloquer le compte).
   - **fait (envoi)** : un message de la boîte d'envoi = upload REST de chaque pièce jointe (`UploadFile`, taille
     annoncée), puis `SendMsgRequest` (`origid`/`rt` pour réponse et transfert), puis effacement local
     (`internal/sync/outgoing.go`). Sans doublon : identifiant d'envoi aléatoire (`suid`, `Draft.SendUID`) tiré à
     la mise en boîte d'envoi, le même à chaque essai ; le serveur ignore un envoi déjà fait (réponse perdue).
     Il ne retient que les 5 derniers `suid` de la boîte, en mémoire. Essai reçu pendant le premier envoi :
     `mail.SENDING_MESSAGE_IN_PENDING_STATE_TRY_AGAIN`, faute passagère ;
   - **à faire** : brouillons (`SaveDraftRequest`), HTML, identités et signatures (`GetInfoRequest`) ;
     temps réel par session SOAP + `NoOpRequest` `wait`,
     la passe ci-dessus restant le rattrapage ; dossiers partagés (points de montage).
   - `Engine.FetchBody` (téléchargement à la demande) peut tourner pendant une passe : l'accès au
     `Remote` est protégé (`remoteMu`, génération pour ne se reconnecter qu'une fois).
   - Ces champs et `modseq:` sont fournis par gosoap v2.4.0, vérifiés par gosoap sur Carbonio CE.
4. Conflits : le serveur fait foi. Si une action échoue définitivement, on annule localement
   et on prévient l'utilisateur.

## Carbonio : API

Carbonio expose l'**API SOAP de Zimbra** en variante JSON.
**Tous les appels passent par la lib [gosoap](https://github.com/RaoH37/gosoap)** (`github.com/RaoH37/gosoap/v2`),
dont l'utilisateur est l'auteur :
- client utilisateur : `zmailbox.New(url, opts...)`, avec `.WithContext(ctx)` pour chaque appel ;
- fautes : `zimbraConnector.FaultCode(err)` / `IsFault(err, code)`.

**S'il manque une requête ou un champ dans gosoap, ne pas le contourner** (pas d'appel HTTP à la main,
pas de fork, pas de `replace` permanent) : **le signaler à l'utilisateur** avec la requête, les champs
et la raison. Il fait la modification dans gosoap.
Pour tester une modification locale de gosoap : un `go.work` non versionné qui pointe vers `../gosoap`.
**État actuel** : `go.mod` demande gosoap v2.7.0 (publiée) ; le projet compile sans `go.work`
(à vérifier avec `GOWORK=off go build ./...` avant un commit qui touche aux appels gosoap).

Fourni par gosoap v2.4.0 à v2.7.0 (à la demande de rdesktop) :
- `FolderResponse` : `Count` (`n`), `ImapModSeq` (`i4ms`, sans accès IMAP requis), `ImapUIDNext`, `ModifiedSequence`, `Revision` ;
- `SearchRequest` : `ResultModeModseq` (remplit `MessageInfo.ModifiedSequence` et `Tags`), `ModifiedSinceQuery(n)` → `modseq:>n`, `limit` plafonné à 1000 par le serveur ;
- REST en flux : `GetMessageContent(id)` (.eml), `GetAttachment(id, part)`, `UploadFile(name, type, r)` ;
- session SOAP : `WithSoapSession(handler)` + `NoOpRequest` avec `Wait` (notifications created/modified/deleted) ;
- `SaveDraftRequest` ; `RetryWaitingDuration` déprécié (aucun retry dans gosoap : à faire dans l'appli) ;
- `TagActionRequest` (`NewTagActionSelector`, `WithName`, `WithColor`, `WithRGB`), depuis v2.5.0 ;
- `SearchRequest` : `Fetch` (`FetchAll`…), `MaxInlinedLength` ; `MessageInfo.Headers` (`_attrs`) et `HeaderValues`
  pour les en-têtes demandés (renvoyés seulement avec `Fetch`), depuis v2.5.1.
- `SendMsgRequestContent.SendUID` (`suid` : envoi sans doublon), depuis v2.7.0 ; v2.6.0 : proxy HTTP (`SetProxy`,
  non utilisé : variables d'environnement `HTTPS_PROXY`… par défaut).

Reste à faire dans gosoap : 2FA dans `AuthRequest` (reporté).

Exemple de requête au format JSON (pour lire les traces gosoap) :

```json
{
  "Header": { "context": { "_jsns": "urn:zimbra", "authToken": "…" } },
  "Body":   { "SearchRequest": { "_jsns": "urn:zimbraMail", "query": "in:inbox", "types": "message" } }
}
```

Les erreurs arrivent dans `Body.Fault` : il faut les mapper vers des erreurs Go typées
(auth expirée, élément introuvable, quota…).

Requêtes principales :

| Besoin | Requête | Namespace |
|---|---|---|
| Connexion | `AuthRequest` → `authToken`, durée de vie | `urn:zimbraAccount` |
| Infos du compte, identités, signatures | `GetInfoRequest` | `urn:zimbraAccount` |
| Arborescence des dossiers | `GetFolderRequest` | `urn:zimbraMail` |
| Création, couleur d'un dossier | `CreateFolderRequest`, `FolderActionRequest` `op=color` | `urn:zimbraMail` |
| Tags : liste, création, modification | `GetTagRequest`, `CreateTagRequest`, `TagActionRequest` | `urn:zimbraMail` |
| ~~Sync incrémentale~~ | ~~`SyncRequest`~~ **interdit** (option ActiveSync payante) | |
| Détection des changements | `GetFolderRequest` (`n`, `i4ms`, `i4next` par dossier) | `urn:zimbraMail` |
| Contenu d'un dossier, recherche | `SearchRequest` `types=message`, `query=inid:"<id>"`, pagination `offset`/`limit`/`more` | `urn:zimbraMail` |
| Lecture d'un message | `GetMsgRequest` (`html=1` si besoin) | `urn:zimbraMail` |
| Actions (lu, déplacer, flag, supprimer) | `MsgActionRequest` (jamais `ConvActionRequest`) | `urn:zimbraMail` |
| Envoi, brouillon | `SendMsgRequest` / `SaveDraftRequest` | `urn:zimbraMail` |
| Notifications, attente de changements | `NoOpRequest` avec `wait=1` | `urn:zimbraMail` |
| Contacts | `GetContactsRequest`, `ContactActionRequest` | `urn:zimbraMail` |

- Pièces jointes : téléchargement par `GET /service/home/~/?id=<msgId>&part=<part>` ;
  upload par `POST /service/upload?fmt=raw`, puis référence à l'`aid` dans `SendMsgRequest`.
- Les ID de dossiers système sont fixes : 1 racine, 2 Réception, 3 Corbeille, 4 Spam,
  5 Envoyés, 6 Brouillons, 7 Contacts, 10 Calendrier.
  Les ID sont des chaînes ; les ID partagés peuvent prendre la forme `zid:id`.

**À vérifier sur une vraie instance avant de coder chaque fonctionnalité** (ne pas présumer) :
- le flux d'authentification Carbonio (2FA, mots de passe d'application, SSO éventuels) ;
- la version du serveur et les différences entre Carbonio CE et Advanced ;
- la disponibilité, sans option payante, des appels utilisés pour la synchronisation.

En cas de doute sur un champ, capturer une vraie réponse JSON, l'anonymiser
et la placer dans `testdata/`.

## Sécurité et vie privée

- Le mot de passe n'est jamais stocké (voir « Chiffrement »).
  Le token Carbonio n'est conservé que si le compte est mémorisé, dans account.db (chiffrée), jamais app.db.
- Ne jamais logguer : tokens, mots de passe, adresses, sujets, contenus de messages.
  **Journal** (`internal/applog`) : métadonnées seulement (étapes, durées, compteurs, ID local du compte,
  ID d'éléments du serveur, codes de faute). Une erreur se journalise **toujours** par `applog.Err(err)`
  (sa catégorie : `unreachable`, `server:<code>`…), **jamais** par son texte, qui peut citer une adresse
  (message d'une faute SOAP) ou un chemin. Nouvelle erreur sentinelle → `applog.RegisterKind` dans un `init`.
  Niveau Info par défaut.
  **Mode debug** : préférence du compte (`PrefDebug` dans account.db, `Session.SetDebug`, menu Fichier > « Diagnostic… »,
  pas de variable d'environnement), conservée jusqu'à ce que l'utilisateur la désactive. Il fait passer
  le journal du compte au niveau Debug (`applog.WithLevel` + `slog.LevelVar`, sans toucher aux autres comptes)
  et trace les échanges SOAP complets dans `accounts/<id>/soap-debug.log` (`applog.Trace`, 20 Mio tournants).
  Cette trace contient des données personnelles en clair (gosoap ne masque que les secrets) : avertissement
  avant l'activation, bandeau tant qu'il est actif, fichier effacé à la désactivation.
  gosoap reçoit toujours `WithDebugMode` + `WithLogger(trace)` (et la trace de `Login` via `carbonio.WithTrace(ctx)`) :
  il ne prépare ni n'écrit rien tant que la trace est arrêtée (`Enabled` faux), d'où l'activation sans reconnexion.
  Des tests vérifient l'absence de données personnelles (`TestLogHasNoPersonalData`, `TestSessionLogHasNoPersonalData`).
- TLS vérifié par défaut. Un éventuel « accepter un certificat auto-signé » doit être explicite,
  restreint à un serveur et mémorisé (empreinte).
- **Affichage des mails HTML** (pas de WebView) : convertir le HTML en contenu Fyne
  (`widget.RichText`), sans jamais exécuter de script.
  - Les images distantes sont bloquées par défaut : elles servent au pistage.
  - Les liens s'ouvrent dans le navigateur système (`fyne.App.OpenURL`), après affichage de l'URL réelle.
  - Le parseur HTML (`golang.org/x/net/html`) est une nouvelle dépendance directe : demander avant.
- **Repli actuel, sans dépendance** (`internal/message`, choix de l'utilisateur en attendant `x/net/html`) :
  un mail uniquement HTML est réduit à son texte (balises, scripts, styles, commentaires retirés ;
  rien n'est chargé). L'UI le signale.
- **Liens cliquables** (option du compte, désactivée par défaut : Fichier > « Propriétés du compte… », préférence
  locale `clickable_links`, `Session.SetClickableLinks`) : `message.Message.Links` (plages d'octets de `Text`,
  http/https seulement) = adresses écrites (`http://`, `https://`, `www.`, ponctuation finale retirée) et liens
  `<a href>` du HTML réduit (repères U+E000/U+E001 pendant la réduction, situés dans le texte par le rang des
  caractères non blancs : le texte est **identique** à celui d'avant l'option). Option active : corps en
  `widget.RichText` (non sélectionnable dans Fyne), bouton « Sélectionner le texte » / « Afficher les liens »
  (retour aux liens à chaque message) ; clic = confirmation avec l'adresse réelle, alerte si le texte du lien est
  une autre adresse (`linkWarning`), « Copier l'adresse », puis `App.OpenURL`. Option inactive : `widget.Label`
  sélectionnable, sans liens. Pas de liens réseau (`file:`, `smb:`, `\\serveur`) : écartés par l'utilisateur.
- **Jeux de caractères** : la stdlib ne connaît que l'UTF-8. UTF-8/ASCII, ISO-8859-1/Windows-1252 et
  ISO-8859-15 sont décodés à la main (`internal/message/charset.go`) ; les autres donnent des U+FFFD,
  et l'UI le signale. Couvrir le reste demanderait `golang.org/x/text` (demander avant).
- Ouverture d'un message (`Session.OpenMessage`) : .eml local, sinon téléchargé à la demande et conservé
  chiffré. Un .eml altéré renvoie une erreur (jamais de contenu partiel affiché sans le dire).
- « Afficher la source » (menu du clic droit sur un message, un seul sélectionné ; pas de bouton dans la barre) : `.eml` brut dans une fenêtre à part (`screen_source.go`,
  `widget.TextGrid` avec `Scroll` activé, lignes préparées hors du thread UI), limité au premier Mio
  (`Session.MessageSource`), bouton « Copier ».
- Lecteur, « De », « À » et « Cc » : une adresse par badge (`addressBadge`, `internal/ui/badge.go` : pastille arrondie,
  texte raccourci par « … » si trop large, petite loupe à droite). Repliée, seuls les badges qui tiennent sur une
  ligne sont affichés (`flowLayout.maxRows`), titre avec le nombre d'adresses (« À (5) : ») ; un clic sur le titre
  (lui seul) déplie tous les badges, à la ligne (`recipientRow`, `internal/ui/recipients.go` ; au-delà de 6 lignes,
  ils défilent) ; un nouveau message replie ; une ligne sans adresse est masquée. La loupe (elle seule) lance une recherche locale de l'adresse en
  expéditeur ou destinataire (`homeScreen.searchAddress`, critère `Criteria.Address`, FTS5 `{sender recipients}`,
  aussi dans la popin : « De, À ou Cc ») ; la popin de recherche n'est pas modifiée.
  Badges des adresses du domaine du compte (`Session.Domain`, comparaison exacte, sans sous-domaines) : fond et
  bordure de la couleur choisie dans Fichier > « Propriétés du compte… » (préférence locale `domain_color` :
  palette des dossiers "1"…"9", "#rrggbb" ou "" = aucune ; défaut bleu ; `Session.SetDomainColor`).
- Pièces jointes : puces sous les destinataires, dans le bloc d'en-tête du lecteur (`attachmentChip`, nom raccourci,
  nom complet au survol, un clic = « Enregistrer… »).
- Les pièces jointes ne sont jamais ouvertes automatiquement : seulement « Enregistrer… », déchiffrées
  et décodées vers le fichier choisi ; nom proposé nettoyé (`safeFilename` : pas de chemin).
- Tests et fixtures : uniquement des données fictives (`alice@example.test`), jamais de vraies adresses.

## Conventions de code

### Store / SQLite

- Toute évolution de schéma = **nouvelle migration** ajoutée à la fin de `migrations`
  (`internal/store/migrations.go`). Ne jamais modifier une migration existante.
- Requêtes paramétrées uniquement (`?`), jamais de concaténation SQL.
- Les fonctions prennent un `context.Context`.
- Écritures multiples = une transaction.
- account.db a été reprise de zéro au passage au fichier chiffré (migration 1 `init_chiffree`) ;
  la règle ci-dessus s'applique de nouveau à partir de là.
- FTS5 : table `messages_fts` sans contenu (`content=''`, `contentless_delete=1`), rowid = `messages.num`
  (clé entière stable ; `messages.id` est l'ID texte du serveur), tenue à jour par des déclencheurs SQL ;
  pour expéditeur et destinataires (JSON), seules les valeurs sont indexées (`json_tree`).
- ncruces/go-sqlite3 : dans `driver.Open(dsn, init, close)`, **le second rappel est appelé à la fermeture**,
  pas à l'ouverture : tout (pragmas, `fts5.Register`) va dans le premier. `PRAGMA hexkey` doit être la
  première instruction d'une connexion chiffrée (`store.openDB`).

### Fyne (v2.8) : pièges déjà rencontrés

- **Threading** : toute modification d'UI depuis une goroutine (sync, timers, réseau) passe par `fyne.Do(...)`.
  Les callbacks de widgets tournent déjà sur le thread UI.
- Pour étendre un widget, l'embarquer puis appeler `ExtendBaseWidget(self)` dans le constructeur.
- Clic droit = `fyne.SecondaryTappable` → méthode **`TappedSecondary`**.
- Un élément de `widget.List`/`widget.Tree` qui gère le clic droit reçoit aussi le clic gauche (le pilote choisit
  l'objet le plus haut qui gère l'un ou l'autre) : lui donner un `Tapped` qui sélectionne, sinon le clic est perdu.
  Le pilote de test ne se comporte pas ainsi : `test.TapCanvas` atteint la ligne de la liste et ne montre pas le défaut.
- `widget.NewTextGrid()` ne défile pas par défaut (`Scroll = ScrollNone` depuis 2.6) : son contenu déborde
  sur les voisins ; mettre `grid.Scroll = fyne.ScrollBoth`.
- `layout.NewRowWrapLayout` garde la hauteur de sa première mise en page (elle ne suit pas un changement de
  largeur) : utiliser `flowLayout` (`internal/ui/flow.go`), qui recalcule la hauteur d'après la largeur et
  demande au parent de refaire sa mise en page (par `fyne.Do`, donc après la mise en page en cours).
- `container.Scroll` mesure au moins 32 px de haut et un `NewVScroll` prend la largeur minimale de son contenu :
  ne l'utiliser que si le défilement est nécessaire (`recipientRow.updateHeight`).
- Pas de tooltip natif : utiliser `TooltipButton` (`internal/ui/tooltip.go`).
- Pas de drag'n'drop entre widgets : `fyne.Draggable` + fantôme dans la couche `overlay` + test de la cible
  à la position absolue du pointeur (`internal/ui/dnd.go` pour la démo, `message_drag.go` pour les messages).
  Un `widget.Tree`/`widget.List` crée des lignes hors écran (position absolue 0,0) : vérifier que le pointeur
  est dans la zone de l'arbre avant de chercher la ligne.
- Tests avec `fyne.io/fyne/v2/test` : `test.Drag` ne remplit pas `DragEvent.AbsolutePosition`, et le pilote de
  test exécute `fyne.Do` tout de suite dans la goroutine appelante (deux tâches `background` touchent alors
  l'UI en parallèle, ce qui n'arrive pas dans l'appli). Pour attendre la fin d'une tâche `background` sans
  course (`go test -race`), ne pas interroger l'UI en boucle : crochet appelé à la fin (`composer.afterTry`).
- Barre d'actions du lecteur en `flowLayout` : elle passe à la ligne quand la colonne est étroite, au lieu
  d'imposer sa largeur minimale à la fenêtre.
- Ne pas utiliser `widget.PopUp` pour un élément de survol : il capte la souris.
  Utiliser la couche `overlay` (`internal/ui/overlay.go`).
- Les listes longues (messages) utilisent `widget.List` (virtualisé), jamais un `VBox` de milliers d'éléments.
- Un label `TextWrapWord` dans une `VBox` ne réserve qu'une ligne et chevauche la suite :
  utiliser des retours à la ligne explicites, ou `controller.showError` pour les messages longs.
- Après `Show`/`Hide`/`SetText` qui change la taille d'un élément, appeler `Refresh()` sur son conteneur.
- Opérations lentes depuis l'UI : helper `background(timeout, work, done)` (`internal/ui/app.go`).
- Vérifier un écran sans affichage : `fyne.io/fyne/v2/test` + `Canvas().Capture()` vers un PNG.
- Aucune opération bloquante (réseau, grosse requête SQL) sur le thread UI.
- La traduction française de Fyne est incomplète (« (Select one) » de `widget.Select`, « Untitled »…) : chaque
  chaîne absente écrit « Translation failure » dans la console. Les compléter dans `internal/ui/translations/fr.json`
  (chargé au lancement par `addTranslations`).
- Police : la police système est chargée au lancement. Une police variable ne rend pas le gras (limite connue) :
  `boldLabel` (`internal/ui/boldlabel.go`, expéditeur et objet des non lus dans la liste) trace alors le texte deux fois,
  décalé d'un pixel (faux gras, `themeHasBold`).
  Paramètres > Interface (`screen_settings.go`) : thème sombre / clair / fort contraste, police (familles .ttf/.otf :
  `fc-list` sous Linux, liste de polices courantes sous Windows et macOS) et taille du texte, appliqués tout de suite
  (`controller.applyUISettings` → nouveau `appTheme` → `Settings().SetTheme`).
- Changement de thème en cours de route : Fyne rafraîchit tout le contenu de la fenêtre (même caché), mais un
  élément dessiné à la main (`canvas.Rectangle`…) doit relire `theme.Color` dans le `Refresh` de son renderer.
  L'écran des paramètres garde l'écran quitté dans la fenêtre, caché, pour qu'il suive le thème.

### Réseau / sync

- `net/http` de la stdlib, un seul `http.Client` partagé, avec timeouts.
  `context` propagé pour pouvoir annuler.
- `account` dépend d'une interface (`Authenticator`…), pas de gosoap : les tests utilisent un faux.
  `internal/carbonio` est testé avec `httptest.Server`, qui renvoie de fausses réponses SOAP JSON.
  **Aucun test n'appelle un vrai serveur.**
- Gestion de l'expiration du token : sur fault d'auth, reconnexion (ou demande à l'utilisateur), puis un seul nouvel essai.

## Tests

- `go test ./...` doit passer sans réseau ni affichage.
- Vault et account : `KDFIterations` (ou l'argument `iterations`) réduit à 1000 dans les tests.
- Store : base temporaire (`t.TempDir()`).
- `carbonio` : fausses réponses SOAP JSON (`internal/carbonio/testdata/`, fictives), servies par `httptest`.
- Moteur de sync : faux serveur en mémoire (`internal/sync/engine_test.go`) qui tient `i4ms`/`modseq` à jour
  comme Carbonio et applique `MsgAction` (fautes simulées par `carbonio.ServerError`) ;
  ajouter un scénario par cas de synchro (déplacement, suppression, pagination…) ; envoi des actions : `outbox_test.go`.
- UI : logique extraite et testée hors Fyne quand c'est possible
  (`fyne.io/fyne/v2/test` est disponible si nécessaire).

## Questions ouvertes (à trancher avec l'utilisateur)

- **2FA** : mécanisme Carbonio de son instance, puis ajout dans gosoap (reporté par l'utilisateur).
- Version et édition de Carbonio ciblées ; URL d'une instance de test.
- Périmètre v1 : mail seul, ou aussi contacts et calendrier ?
