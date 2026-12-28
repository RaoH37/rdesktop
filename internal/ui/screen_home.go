package ui

import (
	"context"
	"errors"
	"image/color"
	"slices"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"

	"github.com/RaoH37/rdesktop/internal/account"
	appsync "github.com/RaoH37/rdesktop/internal/sync"
)

// homeScreen : écran principal d'un compte ouvert. Il affiche uniquement la
// base locale (lisible hors ligne) ; la synchronisation tourne en tâche de
// fond et signale ses changements.
type homeScreen struct {
	c    *controller
	sess *account.Session

	root        fyne.CanvasObject // écran complet, réaffiché après « Annuler » d'un ajout de compte
	debugBanner *widget.Label
	top         *fyne.Container // en-tête, statut et bandeau
	tree        *widget.Tree
	list        *widget.List
	empty       *widget.Label
	preview     *messageReader
	actions     *messageActions
	folders     folderTree
	headers     []appsync.Header
	tags        []appsync.Tag     // triés par nom (sortTags)
	tagColors   map[string]string // couleur par ID de tag (fond des messages tagués)
	tagList     *widget.List
	searches    []appsync.SavedSearch // recherches enregistrées, triées par nom
	searchList  *widget.List          // section « Recherche » (ligne 0 : lien du formulaire)
	searchForm  *searchForm           // popin de recherche, gardée entre deux ouvertures
	search      *appsync.Criteria     // recherche affichée, nil : vue d'un dossier ou d'un tag
	searchID    string                // recherche enregistrée affichée ("" : non enregistrée)
	ov          *overlay              // couche du fantôme de glisser-déposer
	folderRows  []*folderRow          // lignes créées par l'arbre (cibles du glisser-déposer)
	drag        *messageDrag          // glisser d'un message en cours, sinon nil
	dropID      string                // dossier surligné pendant le glisser
	folderID    string                // dossier affiché ("" pendant la vue d'un tag ou d'une recherche)
	tagID       string                // tag affiché (clic sur un tag), "" : vue d'un dossier
	syncing     string                // dossier en cours de synchronisation (indicateur dans l'arbre)
	reader      fyne.CanvasObject     // lecture d'un message (colonne de droite)
	info        *folderInfo           // vue d'un dossier (double-clic), à la place de reader
	selectNext  string                // dossier à sélectionner dès qu'il apparaît (tout juste créé)
	sel         msgSelection          // messages sélectionnés (clic, Ctrl+clic, Maj+clic)
	loadGen     int                   // ignore les chargements dépassés
	asking      bool                  // dialogue de nouveau mot de passe ouvert
	outbox      *widget.Button        // état de la boîte d'envoi (masqué si vide)
	keptFailed  map[int64]bool        // messages refusés gardés pour plus tard (pas rouverts)
	// keepIndex ≥ 0 : après une action, position à resélectionner si le
	// message a quitté la liste (déplacé, supprimé).
	keepIndex int
}

func (c *controller) showHome() { c.buildHome() }

func (c *controller) buildHome() *homeScreen {
	h := &homeScreen{c: c, sess: c.sess, folders: newFolderTree(nil), keepIndex: -1, keptFailed: map[int64]bool{}}
	h.ov = newOverlay() // couche du glisser-déposer et des infobulles

	// Synchroniser, Propriétés, Diagnostic… et Changer de compte : menu
	// Fichier (updateMenu). Pas de ligne d'état : écran minimal.
	h.debugBanner = newDebugBanner()

	h.tree = widget.NewTree(
		func(id widget.TreeNodeID) []widget.TreeNodeID { return h.folders.children[id] },
		func(id widget.TreeNodeID) bool { return id == "" || len(h.folders.children[id]) > 0 },
		func(bool) fyne.CanvasObject {
			r := newFolderRow(h.tapFolder, h.doubleTapFolder, h.folderMenu)
			h.folderRows = append(h.folderRows, r)
			return r
		},
		func(id widget.TreeNodeID, _ bool, o fyne.CanvasObject) {
			r := o.(*folderRow)
			r.set(id, h.folders.label(id), h.folders.color(id), h.tree.IsBranchOpen(id), id == h.syncing)
			r.setDropTarget(id == h.dropID)
		},
	)
	h.tree.OnSelected = h.openFolder
	// Icône dossier ouvert / fermé : la ligne est redessinée au dépliage.
	h.tree.OnBranchOpened = func(id widget.TreeNodeID) { h.tree.RefreshItem(id) }
	h.tree.OnBranchClosed = func(id widget.TreeNodeID) { h.tree.RefreshItem(id) }

	h.list = widget.NewList(
		func() int { return len(h.headers) },
		func() fyne.CanvasObject {
			r := newMessageRow(h.tapMessage, h.dragMessage, h.endMessageDrag)
			r.onMenu = h.messageMenu
			return r
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			m := h.headers[i]
			o.(*messageRow).set(m, time.Now(), messageTagColor(m.Tags, h.tagColors), h.sel.has(m.ID))
		},
	)
	// La sélection est tenue par h.sel (sélection multiple, que widget.List
	// n'a pas) : les clics arrivent sur les lignes (tapMessage). La liste ne
	// sélectionne plus que depuis le clavier (Espace) : clic simple.
	h.list.OnSelected = func(i widget.ListItemID) {
		h.list.Unselect(i)
		if i < len(h.headers) {
			h.clickMessage(h.headers[i].ID, false, false)
		}
	}
	h.empty = widget.NewLabelWithStyle("Synchronisation en cours…", fyne.TextAlignCenter, fyne.TextStyle{Italic: true})
	h.preview = newMessageReader(c)
	h.preview.ov = h.ov
	h.preview.onAddress = h.searchAddress
	h.actions = newMessageActions(h)

	// Trois colonnes : dossiers, liste, lecteur (qui a besoin de hauteur).
	h.reader = container.NewBorder(container.NewVBox(h.actions.bar, widget.NewSeparator()), nil, nil, nil, h.preview.root)
	h.info = newFolderInfo(h)
	h.info.root.Hide()
	right := container.NewHSplit(container.NewStack(h.list, container.NewCenter(h.empty)),
		container.NewStack(h.reader, h.info.root))
	right.Offset = 0.42
	// Colonne des dossiers : le compte dans un bloc à part (pas un nœud de
	// l'arbre), l'arbre des dossiers, puis les sections des recherches et des tags.
	account := newSectionHeader(theme.AccountIcon(), h.sess.Account.Email, func(pos fyne.Position) {
		menu := fyne.NewMenu("", fyne.NewMenuItem("Ajouter un dossier…", func() { h.askSubfolder(userRootID) }))
		widget.ShowPopUpMenuAtPosition(menu, c.win.Canvas(), pos)
	})
	sections := container.NewVSplit(h.newSearchSection(), h.newTagSection())
	tree := container.NewVSplit(h.tree, sections)
	tree.Offset = 0.6
	h.outbox = h.newOutboxButton()
	folders := container.NewBorder(container.NewVBox(h.newComposeButton(), h.outbox, account, widget.NewSeparator()),
		nil, nil, nil, tree)
	split := container.NewHSplit(folders, right)
	split.Offset = 0.18

	h.top = container.NewVBox(h.debugBanner)
	h.root = container.NewStack(container.NewBorder(h.top, nil, nil, nil, split), h.ov.layer)
	c.showScreen(h.root, h)
	h.showDebugBanner()

	h.reload()
	h.checkOutbox()
	sess := h.sess
	sess.StartSync(
		func(st appsync.Status) {
			fyne.Do(func() {
				if c.sess == sess {
					h.showStatus(st)
				}
			})
		},
		func() {
			fyne.Do(func() {
				if c.sess == sess {
					h.reload()
				}
			})
		},
		func(folderID string) {
			fyne.Do(func() {
				if c.sess == sess {
					h.setSyncing(folderID)
				}
			})
		})
	return h
}

// userRootID : racine de la boîte dans Carbonio (USER_ROOT, ID fixe), parent
// des dossiers de premier niveau (« Ajouter un dossier… » sur le bloc du compte).
const userRootID = "1"

// tapFolder : simple clic sur un dossier (la ligne reçoit les clics, voir
// folderRow) : l'ouvre et revient à la lecture des messages.
func (h *homeScreen) tapFolder(id string) {
	h.showReader()
	h.tree.Select(id)
}

// doubleTapFolder : double-clic sur un dossier : l'ouvre et affiche sa vue
// à la place de la lecture des messages.
func (h *homeScreen) doubleTapFolder(id string) {
	h.tree.Select(id)
	if h.info.show(id) {
		h.reader.Hide()
		h.info.root.Show()
	}
}

// folderMenu : menu du clic droit sur un dossier.
func (h *homeScreen) folderMenu(id string, pos fyne.Position) {
	label := "Ajouter un sous-dossier…"
	if id == userRootID {
		label = "Ajouter un dossier…"
	}
	menu := fyne.NewMenu("", fyne.NewMenuItem(label, func() { h.askSubfolder(id) }))
	widget.ShowPopUpMenuAtPosition(menu, h.c.win.Canvas(), pos)
}

// showReader : colonne de droite sur la lecture des messages.
func (h *homeScreen) showReader() {
	if h.reader.Visible() {
		return
	}
	h.info.root.Hide()
	h.reader.Show()
}

// setSyncing affiche l'indicateur au bout de la ligne du dossier en cours de
// synchronisation ("" : aucun).
func (h *homeScreen) setSyncing(folderID string) {
	if folderID == h.syncing {
		return
	}
	old := h.syncing
	h.syncing = folderID
	for _, id := range []string{old, folderID} {
		if id != "" {
			h.tree.RefreshItem(id)
		}
	}
}

// folderRow : ligne de l'arbre des dossiers : icône (dossier ouvert si ses
// sous-dossiers sont affichés, fermé sinon), nom, puis indicateur de
// synchronisation (caché hors synchronisation du dossier).
//
// Elle gère le double-clic (vue du dossier). Fyne envoie alors à la ligne
// aussi les simples clics (après le délai du double-clic) : ils ne vont plus
// à l'arbre, d'où onTap qui fait la sélection.
type folderRow struct {
	widget.BaseWidget
	id          string
	onTap       func(id string)
	onDoubleTap func(id string)
	onMenu      func(id string, pos fyne.Position) // clic droit
	icon        *widget.Icon
	name        *widget.Label
	activity    *widget.Activity
	dropBg      *canvas.Rectangle // surlignage de cible du glisser-déposer
	dropTarget  bool
}

func newFolderRow(onTap, onDoubleTap func(id string), onMenu func(id string, pos fyne.Position)) *folderRow {
	r := &folderRow{onTap: onTap, onDoubleTap: onDoubleTap, onMenu: onMenu,
		icon: widget.NewIcon(theme.FolderIcon()), name: widget.NewLabel(""), activity: widget.NewActivity(),
		dropBg: canvas.NewRectangle(color.Transparent)}
	r.dropBg.StrokeWidth = 2
	r.name.Truncation = fyne.TextTruncateEllipsis
	r.activity.Hide()
	r.ExtendBaseWidget(r)
	return r
}

func (r *folderRow) Tapped(*fyne.PointEvent) {
	if r.onTap != nil {
		r.onTap(r.id)
	}
}

func (r *folderRow) TappedSecondary(ev *fyne.PointEvent) {
	if r.onMenu != nil {
		r.onMenu(r.id, ev.AbsolutePosition)
	}
}

func (r *folderRow) DoubleTapped(*fyne.PointEvent) {
	if r.onDoubleTap != nil {
		r.onDoubleTap(r.id)
	}
}

func (r *folderRow) set(id, name, color string, open, syncing bool) {
	r.id = id
	r.name.SetText(name)
	r.icon.SetResource(folderIcon(open, color))
	r.setSyncing(syncing)
}

// setSyncing affiche ou cache l'indicateur de synchronisation.
func (r *folderRow) setSyncing(syncing bool) {
	if syncing == r.activity.Visible() {
		return
	}
	if syncing {
		r.activity.Show()
		r.activity.Start()
	} else {
		r.activity.Stop()
		r.activity.Hide()
	}
	r.Refresh()
}

// setDropTarget surligne la ligne pendant qu'un message la survole.
func (r *folderRow) setDropTarget(on bool) {
	if on == r.dropTarget {
		return
	}
	r.dropTarget = on
	r.applyDropColors()
}

func (r *folderRow) applyDropColors() {
	r.dropBg.FillColor, r.dropBg.StrokeColor = color.Transparent, color.Transparent
	if r.dropTarget {
		r.dropBg.FillColor = theme.Color(theme.ColorNameSelection)
		r.dropBg.StrokeColor = theme.Color(theme.ColorNamePrimary)
	}
	r.dropBg.CornerRadius = theme.InputRadiusSize()
	r.dropBg.Refresh()
}

func (r *folderRow) CreateRenderer() fyne.WidgetRenderer {
	row := container.NewStack(r.dropBg, container.NewBorder(nil, nil, r.icon, r.activity, r.name))
	return &folderRowRenderer{WidgetRenderer: widget.NewSimpleRenderer(row), r: r}
}

// folderRowRenderer reprend les couleurs du surlignage à chaque Refresh
// (changement de thème).
type folderRowRenderer struct {
	fyne.WidgetRenderer
	r *folderRow
}

func (rr *folderRowRenderer) Refresh() {
	rr.r.applyDropColors()
	rr.WidgetRenderer.Refresh()
}

// deleteAccount : action « Supprimer ce compte… » du menu. Les actions en
// attente d'envoi sont signalées dans la confirmation.
func (h *homeScreen) deleteAccount() {
	sess := h.sess
	background(10*time.Second, sess.PendingActions, func(pending int, err error) {
		if h.c.sess != sess {
			return
		}
		h.c.confirmDelete(sess.Account.Email, pending, func() { h.c.deleteAccount(sess.Account.ID) })
	})
}

// syncNow : action « Synchroniser » du menu.
func (h *homeScreen) syncNow() {
	h.asking = false
	h.sess.SyncNow()
}

// showStatus : aucune ligne d'état à l'écran ; seuls les cas qui demandent
// l'utilisateur (modifications refusées, mot de passe changé) s'affichent.
func (h *homeScreen) showStatus(st appsync.Status) {
	if n := st.Result.Rejected; n > 0 && !st.Running {
		dialog.ShowInformation("Modifications refusées", rejectedText(n), h.c.win)
	}
	if !st.Running {
		h.checkOutbox() // messages envoyés, ou refusés (rouverts)
	}
	if (errors.Is(st.Err, account.ErrPasswordChanged) || errors.Is(st.Err, account.ErrNeedPassword)) && !h.asking {
		h.asking = true
		h.c.askNewPassword(h.sess, errors.Is(st.Err, account.ErrNeedPassword), func() {
			h.asking = false
			h.sess.SyncNow()
		})
	}
}

// reload relit les dossiers et les tags, puis les messages du dossier affiché.
func (h *homeScreen) reload() {
	sess := h.sess
	h.reloadTags()
	h.reloadSearches()
	background(30*time.Second, sess.Folders, func(folders []appsync.Folder, err error) {
		if h.c.sess != sess {
			return
		}
		if err != nil {
			dialog.ShowInformation("Erreur", userMessage(err), h.c.win)
			return
		}
		h.folders = newFolderTree(folders)
		h.tree.Refresh()
		if id := h.selectNext; id != "" {
			if f, ok := h.folders.byID[id]; ok {
				h.selectNext = ""
				if f.ParentID != userRootID {
					h.tree.OpenBranch(f.ParentID)
				}
				h.tree.ScrollTo(id)
				h.tree.Select(id)
			}
		}
		if h.info.root.Visible() && !h.info.show(h.info.folderID) {
			h.showReader() // dossier disparu
		}
		if _, ok := h.folders.byID[h.folderID]; ok || h.tagID != "" || h.search != nil {
			h.loadHeaders() // tag disparu : voir reloadTags
			return
		}
		// Premier affichage, ou dossier disparu : Réception par défaut.
		h.folderID = ""
		if _, ok := h.folders.byID["2"]; ok {
			h.tree.Select("2") // déclenche openFolder
		} else {
			h.showHeaders(nil)
		}
	})
}

// reloadTags relit les tags depuis la base.
func (h *homeScreen) reloadTags() {
	sess := h.sess
	background(10*time.Second, sess.Tags, func(tags []appsync.Tag, err error) {
		if h.c.sess != sess || err != nil {
			return // erreur de lecture : déjà signalée par la lecture des dossiers
		}
		sortTags(tags)
		h.tags = tags
		h.tagList.Refresh()
		if h.tagID != "" {
			// Le tag affiché garde sa sélection (sa position a pu changer) ;
			// supprimé : retour à la Réception.
			if i := slices.IndexFunc(tags, func(t appsync.Tag) bool { return t.ID == h.tagID }); i >= 0 {
				h.tagList.Select(i)
			} else {
				h.tagID = ""
				h.tagList.UnselectAll()
				h.tree.Select("2")
			}
		}
		h.tagColors = tagColors(tags)
		h.list.Refresh() // fond des messages tagués
	})
}

func (h *homeScreen) openFolder(id widget.TreeNodeID) {
	if id == h.folderID {
		return
	}
	if h.tagID != "" {
		h.tagID = ""
		h.tagList.UnselectAll()
	}
	h.leaveSearch()
	h.folderID, h.keepIndex = id, -1
	h.sel.only("")
	h.preview.clear()
	h.actions.update(nil)
	h.loadHeaders()
}

// openTag affiche les messages qui portent le tag id (tous dossiers, hors
// corbeille et spam) ; aucun dossier n'est alors sélectionné.
func (h *homeScreen) openTag(id string) {
	if id == h.tagID {
		return
	}
	h.tree.UnselectAll()
	h.leaveSearch()
	h.folderID, h.tagID, h.keepIndex = "", id, -1
	h.sel.only("")
	h.showReader()
	h.preview.clear()
	h.actions.update(nil)
	h.loadHeaders()
}

// loadHeaders lit les messages du dossier ou du tag affiché.
func (h *homeScreen) loadHeaders() {
	h.loadGen++
	gen, sess, folderID, tagID, search := h.loadGen, h.sess, h.folderID, h.tagID, h.search
	background(30*time.Second,
		func(ctx context.Context) ([]appsync.Header, error) {
			if search != nil {
				return sess.Search(ctx, *search)
			}
			if tagID != "" {
				return sess.TagHeaders(ctx, tagID)
			}
			return sess.Headers(ctx, folderID)
		},
		func(hs []appsync.Header, err error) {
			if h.c.sess != sess || gen != h.loadGen {
				return
			}
			if err != nil {
				dialog.ShowInformation("Erreur", userMessage(err), h.c.win)
				return
			}
			h.showHeaders(hs)
		})
}

func (h *homeScreen) showHeaders(hs []appsync.Header) {
	h.headers = hs
	switch {
	case len(hs) > 0:
		h.empty.Hide()
	case len(h.folders.byID) == 0:
		h.empty.SetText("Synchronisation en cours…")
		h.empty.Show()
	case h.search != nil:
		h.empty.SetText("Aucun message trouvé")
		h.empty.Show()
	case h.tagID != "":
		h.empty.SetText("Aucun message avec ce tag")
		h.empty.Show()
	default:
		h.empty.SetText("Aucun message")
		h.empty.Show()
	}
	keep := h.keepIndex
	h.keepIndex = -1
	// Garde la sélection des messages toujours là (leurs drapeaux ont pu
	// changer : boutons mis à jour).
	h.sel.prune(h.order())
	if h.sel.len() == 0 && keep >= 0 && len(hs) > 0 {
		// Messages déplacés ou supprimés par l'utilisateur : on passe au suivant.
		h.sel.only(hs[min(keep, len(hs)-1)].ID)
	}
	h.selectionChanged()
}

// order : ID des messages affichés, dans l'ordre de la liste.
func (h *homeScreen) order() []string {
	ids := make([]string, len(h.headers))
	for i, m := range h.headers {
		ids[i] = m.ID
	}
	return ids
}

// tapMessage : clic sur une ligne de message ; Ctrl (Cmd sur macOS) et Maj
// sont lus sur le pilote au moment du clic.
func (h *homeScreen) tapMessage(m appsync.Header) {
	var mods fyne.KeyModifier
	if d, ok := fyne.CurrentApp().Driver().(desktop.Driver); ok {
		mods = d.CurrentKeyModifiers()
	}
	h.clickMessage(m.ID, mods&(fyne.KeyModifierControl|fyne.KeyModifierSuper) != 0, mods&fyne.KeyModifierShift != 0)
}

// clickMessage applique un clic (voir msgSelection.click) puis met l'écran à jour.
func (h *homeScreen) clickMessage(id string, toggle, extend bool) {
	h.sel.click(h.order(), id, toggle, extend)
	h.showReader()
	h.selectionChanged()
}

// moveSelection : flèche haut (delta -1) ou bas (+1) ; avec Maj, étend la
// sélection depuis l'ancre (comme Maj+clic). La ligne reste visible.
func (h *homeScreen) moveSelection(delta int, extend bool) {
	order := h.order()
	id := h.sel.step(order, delta)
	if id == "" || (id == h.sel.current && h.sel.len() == 1 && !extend) {
		return
	}
	h.clickMessage(id, false, extend)
	h.list.ScrollTo(h.indexOf(id))
}

// selectionChanged met à jour la liste, la barre d'actions et le lecteur :
// un message sélectionné s'ouvre (et passe en lu), plusieurs s'annoncent
// seulement, les actions s'appliquent alors à tous.
func (h *homeScreen) selectionChanged() {
	h.list.Refresh()
	m := h.current()
	h.actions.update(m)
	switch {
	case m == nil:
		h.preview.clear()
	case h.sel.len() > 1:
		h.preview.showMany(h.sel.len())
	default:
		opened := m.ID != h.preview.id // et non simple rechargement de la liste
		h.preview.open(h.sess, *m)
		if opened && m.Unread() { // lu à l'ouverture
			h.runOn([]appsync.Header{*m}, func(ctx context.Context, s *account.Session, ids []string) error {
				return s.MarkRead(ctx, ids, true)
			})
		}
	}
}

// selectedHeaders : messages sélectionnés, dans l'ordre de la liste.
func (h *homeScreen) selectedHeaders() []appsync.Header {
	var out []appsync.Header
	for _, m := range h.headers {
		if h.sel.has(m.ID) {
			out = append(out, m)
		}
	}
	return out
}

// indexOf renvoie la position du message id dans la liste, -1 s'il n'y est pas.
func (h *homeScreen) indexOf(id string) int {
	if id == "" {
		return -1
	}
	for i, x := range h.headers {
		if x.ID == id {
			return i
		}
	}
	return -1
}

// current renvoie le dernier message cliqué parmi la sélection, nil s'il
// n'y en a pas.
func (h *homeScreen) current() *appsync.Header {
	if i := h.indexOf(h.sel.current); i >= 0 {
		m := h.headers[i]
		return &m
	}
	return nil
}

// messageRow : une ligne de la liste des messages (correspondant et date,
// puis objet). Gras et pastille pour les non lus.
type messageRow struct {
	widget.BaseWidget
	msg           appsync.Header // message affiché (clic, glisser-déposer)
	onTap         func(m appsync.Header)
	onDrag        func(m appsync.Header, ev *fyne.DragEvent)
	onDragEnd     func()
	onMenu        func(m appsync.Header, pos fyne.Position) // clic droit
	bg            *canvas.Rectangle                         // sélection, couleur du premier tag du message
	from, subject *boldLabel                                // gras si non lu
	date          *widget.Label
	icons         [statusCount]*widget.Icon // états, à gauche de la date
	iconBox, top  *fyne.Container
}

func newMessageRow(onTap func(appsync.Header), onDrag func(appsync.Header, *fyne.DragEvent), onDragEnd func()) *messageRow {
	// Date du modèle au plus large format : List dimensionne les lignes
	// d'après le modèle.
	r := &messageRow{onTap: onTap, onDrag: onDrag, onDragEnd: onDragEnd, bg: canvas.NewRectangle(color.Transparent),
		from: newBoldLabel(), subject: newBoldLabel(), date: widget.NewLabel("00/00/0000")}
	r.bg.CornerRadius = theme.InputRadiusSize()
	for i := range r.icons {
		r.icons[i] = widget.NewIcon(messageStatus(i).icon())
		r.icons[i].Hide()
	}
	r.ExtendBaseWidget(r)
	return r
}

func (r *messageRow) CreateRenderer() fyne.WidgetRenderer {
	r.iconBox = container.NewHBox()
	for _, ic := range r.icons {
		r.iconBox.Add(ic)
	}
	r.top = container.NewBorder(nil, nil, nil, container.NewHBox(r.iconBox, r.date), r.from)
	return widget.NewSimpleRenderer(container.NewStack(r.bg, container.NewVBox(r.top, r.subject)))
}

// Tapped : clic sur la ligne (sélection ; reçu à la place de la liste).
func (r *messageRow) Tapped(*fyne.PointEvent) {
	if r.onTap != nil && r.msg.ID != "" {
		r.onTap(r.msg)
	}
}

// TappedSecondary : clic droit sur la ligne, menu des actions (messageMenu).
func (r *messageRow) TappedSecondary(ev *fyne.PointEvent) {
	if r.onMenu != nil && r.msg.ID != "" {
		r.onMenu(r.msg, ev.AbsolutePosition)
	}
}

// Dragged, DragEnd : glisser la ligne vers un dossier (message_drag.go).
func (r *messageRow) Dragged(ev *fyne.DragEvent) {
	if r.onDrag == nil || r.msg.ID == "" {
		return
	}
	if ev.AbsolutePosition.IsZero() { // pilote qui ne la fournit pas (tests)
		e := *ev
		if d := fyne.CurrentApp().Driver(); d != nil {
			e.AbsolutePosition = d.AbsolutePositionForObject(r).Add(ev.Position).Add(ev.Dragged)
		}
		ev = &e
	}
	r.onDrag(r.msg, ev)
}

func (r *messageRow) DragEnd() {
	if r.onDragEnd != nil {
		r.onDragEnd()
	}
}

// set affiche le message h ; tagColor : couleur de son premier tag ("" :
// aucune) ; selected : dans la sélection (fond de sélection, ou contour de la
// couleur d'accent si la ligne a déjà le fond de son tag).
func (r *messageRow) set(h appsync.Header, now time.Time, tagColor string, selected bool) {
	r.msg = h
	bg := tagBackground(tagColor)
	var stroke color.Color = color.Transparent
	switch {
	case selected && tagColor != "": // le fond du tag reste : contour
		stroke = theme.Color(theme.ColorNamePrimary)
	case selected:
		bg = theme.Color(theme.ColorNameSelection)
	}
	if bg != r.bg.FillColor || stroke != r.bg.StrokeColor {
		r.bg.FillColor, r.bg.StrokeColor, r.bg.StrokeWidth = bg, stroke, 2
		r.bg.Refresh()
	}
	from := listCorrespondent(h)
	if h.Unread() {
		from = "● " + from
	}
	r.from.set(from, h.Unread())
	r.subject.set(listSubject(h), h.Unread())
	r.date.SetText(listDate(h.Date, now))
	var on [statusCount]bool
	for _, s := range messageStatuses(h) {
		on[s] = true
	}
	for i, ic := range r.icons {
		ic.Hidden = !on[i]
	}
	if r.top != nil { // largeur des icônes changée : refaire la mise en page
		r.iconBox.Refresh()
		r.top.Refresh()
	}
	r.Refresh()
}

// askNewPassword : le serveur refuse le mot de passe qui a ouvert le compte
// local, ou (expired) le compte a été ouvert par le trousseau et la session
// sur le serveur a expiré. On demande le mot de passe, qui re-protège le
// compte local et reste en mémoire pour se reconnecter.
func (c *controller) askNewPassword(sess *account.Session, expired bool, done func()) {
	entry := widget.NewPasswordEntry()
	title := "Nouveau mot de passe"
	msg := widget.NewLabel("Le serveur refuse votre mot de passe actuel.\n" +
		"S'il a été changé, saisissez le nouveau. Vous pouvez aussi continuer hors ligne.")
	if expired {
		title = "Mot de passe"
		msg.SetText("Votre session sur le serveur a expiré.\n" +
			"Saisissez votre mot de passe pour reprendre la synchronisation.\n" +
			"Vous pouvez aussi continuer hors ligne.")
	}
	dialog.ShowCustomConfirm(title, "Valider", "Continuer hors ligne",
		container.NewVBox(msg, entry), func(ok bool) {
			if !ok {
				return
			}
			pw := entry.Text
			background(30*time.Second,
				func(ctx context.Context) (struct{}, error) { return struct{}{}, sess.UpdatePassword(ctx, pw) },
				func(_ struct{}, err error) {
					if err != nil {
						dialog.ShowInformation("Mot de passe", userMessage(err), c.win)
						return
					}
					done()
				})
		}, c.win)
}

// errorScreen affiche une erreur bloquante.
func errorScreen(msg string) fyne.CanvasObject {
	l := widget.NewLabel(msg)
	l.Wrapping = fyne.TextWrapWord
	return card(460, l)
}
