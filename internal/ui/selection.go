package ui

import "slices"

// msgSelection : messages sélectionnés dans la liste (clic, Ctrl+clic,
// Maj+clic), indépendante de Fyne. order est l'ordre de la liste affichée.
type msgSelection struct {
	ids     map[string]bool
	anchor  string // point de départ de Maj+clic
	current string // dernier message cliqué (lu dans le lecteur si seul)
}

// click applique un clic sur id. toggle : Ctrl (Cmd sur macOS), ajoute ou
// retire id ; extend : Maj, plage depuis l'ancre (ajoutée à la sélection
// avec toggle, sinon la remplace).
func (s *msgSelection) click(order []string, id string, toggle, extend bool) {
	if s.ids == nil {
		s.ids = map[string]bool{}
	}
	a := slices.Index(order, s.anchor)
	switch {
	case extend && a >= 0:
		b := slices.Index(order, id)
		if b < 0 {
			return
		}
		if !toggle {
			clear(s.ids)
		}
		for _, x := range order[min(a, b) : max(a, b)+1] {
			s.ids[x] = true
		}
		s.current = id
	case toggle:
		s.anchor = id
		if s.ids[id] {
			delete(s.ids, id)
			if s.current == id {
				s.current = s.first(order)
			}
			return
		}
		s.ids[id] = true
		s.current = id
	default:
		s.only(id)
	}
}

// only sélectionne seulement id ("" : rien).
func (s *msgSelection) only(id string) {
	s.ids = map[string]bool{}
	s.anchor, s.current = id, id
	if id != "" {
		s.ids[id] = true
	}
}

// prune retire les messages qui ne sont plus dans la liste.
func (s *msgSelection) prune(order []string) {
	present := make(map[string]bool, len(order))
	for _, id := range order {
		present[id] = true
	}
	for id := range s.ids {
		if !present[id] {
			delete(s.ids, id)
		}
	}
	if !s.ids[s.current] {
		s.current = s.first(order)
	}
	if !present[s.anchor] {
		s.anchor = s.current
	}
}

// has : id est-il sélectionné ?
func (s *msgSelection) has(id string) bool { return s.ids[id] }

func (s *msgSelection) len() int { return len(s.ids) }

// list : ID sélectionnés, dans l'ordre de la liste.
func (s *msgSelection) list(order []string) []string {
	var out []string
	for _, id := range order {
		if s.ids[id] {
			out = append(out, id)
		}
	}
	return out
}

// first : premier message sélectionné dans l'ordre de la liste, "" sinon.
func (s *msgSelection) first(order []string) string {
	for _, id := range order {
		if s.ids[id] {
			return id
		}
	}
	return ""
}

// step : flèche haut (delta -1) ou bas (+1). Renvoie le message suivant ou
// précédent du message courant dans order ("" si la liste est vide), sans
// sortir de la liste ; sans message courant, le premier de la liste.
func (s *msgSelection) step(order []string, delta int) string {
	if len(order) == 0 {
		return ""
	}
	i := slices.Index(order, s.current)
	if i < 0 {
		return order[0]
	}
	return order[max(0, min(len(order)-1, i+delta))]
}
