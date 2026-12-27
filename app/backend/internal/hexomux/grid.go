package hexomux

import (
	"fmt"
	"unicode/utf8"
)

// ColorKind identifies the color representation tag.
type ColorKind uint8

const (
	ColorDefault ColorKind = 0
	ColorIndexed ColorKind = 1
	ColorRGB     ColorKind = 2
)

// DecodeColorKind validates a raw u8 ColorKind byte.
func DecodeColorKind(raw uint8) (ColorKind, error) {
	k := ColorKind(raw)
	//exhaustive:enforce
	switch k {
	case ColorDefault, ColorIndexed, ColorRGB:
		return k, nil
	}
	return 0, fmt.Errorf("%w: unknown color tag %d", ErrInvalidValue, raw)
}

// String returns the canonical ColorKind string.
func (k ColorKind) String() string {
	//exhaustive:enforce
	switch k {
	case ColorDefault:
		return "default"
	case ColorIndexed:
		return "indexed"
	case ColorRGB:
		return "rgb"
	}
	return fmt.Sprintf("ColorKind(%d)", uint8(k))
}

// ParseColorKind parses a canonical ColorKind string.
func ParseColorKind(s string) (ColorKind, error) {
	switch s {
	case "default":
		return ColorDefault, nil
	case "indexed":
		return ColorIndexed, nil
	case "rgb":
		return ColorRGB, nil
	default:
		return 0, fmt.Errorf("%w: unknown color kind %q", ErrInvalidValue, s)
	}
}

// Color represents a terminal cell color.
type Color struct {
	Kind  ColorKind
	Index uint8
	R     uint8
	G     uint8
	B     uint8
}

func (c Color) encode(w *WireWriter) error {
	//exhaustive:enforce
	switch c.Kind {
	case ColorDefault:
		w.WriteUint8(0)
		return nil
	case ColorIndexed:
		w.WriteUint8(1)
		w.WriteUint8(c.Index)
		return nil
	case ColorRGB:
		w.WriteUint8(2)
		w.WriteUint8(c.R)
		w.WriteUint8(c.G)
		w.WriteUint8(c.B)
		return nil
	}
	return fmt.Errorf("%w: unknown color kind %d", ErrInvalidValue, c.Kind)
}

func decodeColor(r *WireReader) (Color, error) {
	raw, err := r.ReadUint8()
	if err != nil {
		return Color{}, err
	}
	kind, err := DecodeColorKind(raw)
	if err != nil {
		return Color{}, err
	}
	//exhaustive:enforce
	switch kind {
	case ColorDefault:
		return Color{Kind: ColorDefault}, nil
	case ColorIndexed:
		idx, err := r.ReadUint8()
		if err != nil {
			return Color{}, err
		}
		return Color{Kind: ColorIndexed, Index: idx}, nil
	case ColorRGB:
		rgb, err := r.ReadExact(3)
		if err != nil {
			return Color{}, err
		}
		return Color{Kind: ColorRGB, R: rgb[0], G: rgb[1], B: rgb[2]}, nil
	}
	return Color{}, fmt.Errorf("%w: unknown color kind %d", ErrInvalidValue, kind)
}

// CellAttrs holds SGR attribute bitflags.
type CellAttrs uint16

const (
	CellAttrNone            CellAttrs = 0
	CellAttrBold            CellAttrs = 1 << 0
	CellAttrFaint           CellAttrs = 1 << 1
	CellAttrItalic          CellAttrs = 1 << 2
	CellAttrUnderlineSingle CellAttrs = 1 << 3
	CellAttrUnderlineDouble CellAttrs = 1 << 4
	CellAttrUnderlineCurly  CellAttrs = 1 << 5
	CellAttrUnderlineDotted CellAttrs = 1 << 6
	CellAttrUnderlineDashed CellAttrs = 1 << 7
	CellAttrBlink           CellAttrs = 1 << 8
	CellAttrInverse         CellAttrs = 1 << 9
	CellAttrInvisible       CellAttrs = 1 << 10
	CellAttrStrikethrough   CellAttrs = 1 << 11
	CellAttrOverline        CellAttrs = 1 << 12

	wireHasHyperlink      CellAttrs = 1 << 13
	wireHasUnderlineColor CellAttrs = 1 << 14
	wireAttrReservedBit   CellAttrs = 1 << 15
	publicCellAttrMask    CellAttrs = (1 << 13) - 1
)

// CellStyle holds visual styling for a terminal grid cell.
type CellStyle struct {
	FG             Color
	BG             Color
	UnderlineColor Color
	Attrs          CellAttrs
	HyperlinkID    uint32
}

// IsDefault reports whether the style is completely default.
func (s CellStyle) IsDefault() bool {
	return s == (CellStyle{})
}

func (s CellStyle) encode(w *WireWriter) error {
	if err := s.FG.encode(w); err != nil {
		return err
	}
	if err := s.BG.encode(w); err != nil {
		return err
	}
	wireAttrs := s.Attrs & publicCellAttrMask
	hasULColor := s.UnderlineColor.Kind != ColorDefault
	hasLink := s.HyperlinkID != 0
	if hasULColor {
		wireAttrs |= wireHasUnderlineColor
	}
	if hasLink {
		wireAttrs |= wireHasHyperlink
	}
	w.WriteUint16(uint16(wireAttrs))
	if hasULColor {
		if err := s.UnderlineColor.encode(w); err != nil {
			return err
		}
	}
	if hasLink {
		w.WriteUint32(s.HyperlinkID)
	}
	return nil
}

func decodeCellStyle(r *WireReader) (CellStyle, error) {
	fg, err := decodeColor(r)
	if err != nil {
		return CellStyle{}, err
	}
	bg, err := decodeColor(r)
	if err != nil {
		return CellStyle{}, err
	}
	rawAttrs, err := r.ReadUint16()
	if err != nil {
		return CellStyle{}, err
	}
	attrs := CellAttrs(rawAttrs)
	if (attrs & wireAttrReservedBit) != 0 {
		return CellStyle{}, fmt.Errorf("%w: reserved bit 15 set in cell attrs 0x%04x", ErrInvalidValue, rawAttrs)
	}
	var ulColor Color
	if (attrs & wireHasUnderlineColor) != 0 {
		ulColor, err = decodeColor(r)
		if err != nil {
			return CellStyle{}, err
		}
	}
	var linkID uint32
	if (attrs & wireHasHyperlink) != 0 {
		linkID, err = r.ReadUint32()
		if err != nil {
			return CellStyle{}, err
		}
	}
	return CellStyle{
		FG:             fg,
		BG:             bg,
		UnderlineColor: ulColor,
		Attrs:          attrs & publicCellAttrMask,
		HyperlinkID:    linkID,
	}, nil
}

// CellWidth classifies wide-character cell occupancy.
type CellWidth uint8

const (
	CellWidthNormal     CellWidth = 0
	CellWidthWide       CellWidth = 1
	CellWidthSpacerTail CellWidth = 2
	CellWidthSpacerHead CellWidth = 3
)

// DecodeCellWidth validates a raw 2-bit CellWidth value.
func DecodeCellWidth(raw uint8) (CellWidth, error) {
	w := CellWidth(raw)
	//exhaustive:enforce
	switch w {
	case CellWidthNormal, CellWidthWide, CellWidthSpacerTail, CellWidthSpacerHead:
		return w, nil
	}
	return 0, fmt.Errorf("%w: invalid cell width %d", ErrInvalidValue, raw)
}

// String returns the canonical CellWidth string.
func (w CellWidth) String() string {
	//exhaustive:enforce
	switch w {
	case CellWidthNormal:
		return "normal"
	case CellWidthWide:
		return "wide"
	case CellWidthSpacerTail:
		return "spacerTail"
	case CellWidthSpacerHead:
		return "spacerHead"
	}
	return fmt.Sprintf("CellWidth(%d)", uint8(w))
}

// ParseCellWidth parses a canonical CellWidth string.
func ParseCellWidth(s string) (CellWidth, error) {
	switch s {
	case "normal":
		return CellWidthNormal, nil
	case "wide":
		return CellWidthWide, nil
	case "spacerTail":
		return CellWidthSpacerTail, nil
	case "spacerHead":
		return CellWidthSpacerHead, nil
	default:
		return 0, fmt.Errorf("%w: unknown cell width %q", ErrInvalidValue, s)
	}
}

// CellContentKind classifies the content stored in a cell.
type CellContentKind uint8

const (
	CellContentEmpty    CellContentKind = 0
	CellContentASCII    CellContentKind = 1
	CellContentRune     CellContentKind = 2
	CellContentGrapheme CellContentKind = 3
)

// DecodeCellContentKind validates a raw 2-bit CellContentKind value.
func DecodeCellContentKind(raw uint8) (CellContentKind, error) {
	k := CellContentKind(raw)
	//exhaustive:enforce
	switch k {
	case CellContentEmpty, CellContentASCII, CellContentRune, CellContentGrapheme:
		return k, nil
	}
	return 0, fmt.Errorf("%w: invalid cell content kind %d", ErrInvalidValue, raw)
}

// String returns the canonical CellContentKind string.
func (k CellContentKind) String() string {
	//exhaustive:enforce
	switch k {
	case CellContentEmpty:
		return "empty"
	case CellContentASCII:
		return "ascii"
	case CellContentRune:
		return "rune"
	case CellContentGrapheme:
		return "grapheme"
	}
	return fmt.Sprintf("CellContentKind(%d)", uint8(k))
}

// ParseCellContentKind parses a canonical CellContentKind string.
func ParseCellContentKind(s string) (CellContentKind, error) {
	switch s {
	case "empty":
		return CellContentEmpty, nil
	case "ascii":
		return CellContentASCII, nil
	case "rune":
		return CellContentRune, nil
	case "grapheme":
		return CellContentGrapheme, nil
	default:
		return 0, fmt.Errorf("%w: unknown cell content kind %q", ErrInvalidValue, s)
	}
}

// CellContent holds the text content of a single grid cell.
type CellContent struct {
	Kind     CellContentKind
	Char     rune
	Grapheme string
}

// Cell is a single terminal grid cell.
type Cell struct {
	Content CellContent
	Width   CellWidth
	Style   CellStyle
}

// RowFlags holds per-row presentation and wrapping flags.
type RowFlags uint8

const (
	RowFlagsNone            RowFlags = 0
	RowFlagWrapped          RowFlags = 1 << 0
	RowFlagDoubleWidth      RowFlags = 1 << 1
	RowFlagDoubleHeightTop  RowFlags = 1 << 2
	RowFlagDoubleHeightBot  RowFlags = 1 << 3
	knownRowFlagsMask                = RowFlagWrapped | RowFlagDoubleWidth | RowFlagDoubleHeightTop | RowFlagDoubleHeightBot
)

// Validate rejects unknown RowFlags bits.
func (f RowFlags) Validate() error {
	if (f & ^knownRowFlagsMask) != 0 {
		return fmt.Errorf("%w: unknown row flags 0x%02x", ErrInvalidValue, uint8(f))
	}
	return nil
}

// GridRow is a full row of terminal cells with RLE + style-reuse wire encoding.
type GridRow struct {
	Flags RowFlags
	Cells []Cell
}

// BlankGridRow returns a row of cols blank cells.
func BlankGridRow(cols uint16) GridRow {
	return GridRow{
		Flags: RowFlagsNone,
		Cells: make([]Cell, int(cols)),
	}
}

func (row GridRow) encode(expectedCols uint16, w *WireWriter) error {
	if err := row.Flags.Validate(); err != nil {
		return err
	}
	if len(row.Cells) != int(expectedCols) {
		return fmt.Errorf("%w: grid_row has %d cells, expected %d", ErrInvalidValue, len(row.Cells), expectedCols)
	}
	w.WriteUint8(uint8(row.Flags))
	countOffset := w.Len()
	w.WriteUint16(0)

	var entryCount int
	var prevStyle *CellStyle
	idx := 0
	total := len(row.Cells)

	for idx < total {
		cell := row.Cells[idx]
		repeat := uint16(1)
		for idx+int(repeat) < total && repeat < ^uint16(0) && row.Cells[idx+int(repeat)] == cell {
			repeat++
		}
		idx += int(repeat)
		entryCount++

		contentKind, err := classifyCellContent(cell.Content)
		if err != nil {
			return err
		}
		if _, err := DecodeCellWidth(uint8(cell.Width)); err != nil {
			return err
		}

		reusePrev := prevStyle != nil && *prevStyle == cell.Style
		isDefault := !reusePrev && cell.Style.IsDefault()
		hasRepeat := repeat > 1

		hdr := uint8(cell.Width) & 0x03
		hdr |= (uint8(contentKind) & 0x03) << 2
		if reusePrev {
			hdr |= 1 << 4
		}
		if isDefault {
			hdr |= 1 << 5
		}
		if hasRepeat {
			hdr |= 1 << 6
		}
		w.WriteUint8(hdr)

		if hasRepeat {
			w.WriteUint16(repeat)
		}
		if !reusePrev && !isDefault {
			if err := cell.Style.encode(w); err != nil {
				return err
			}
		}
		styleCopy := cell.Style
		prevStyle = &styleCopy

		//exhaustive:enforce
		switch contentKind {
		case CellContentEmpty:
			// No payload bytes for empty cell content.
		case CellContentASCII:
			w.WriteUint8(uint8(cell.Content.Char))
		case CellContentRune:
			w.WriteUint32(uint32(cell.Content.Char))
		case CellContentGrapheme:
			w.WriteUint8(uint8(len(cell.Content.Grapheme)))
			w.WriteRaw([]byte(cell.Content.Grapheme))
		}
	}

	if entryCount > int(^uint16(0)) {
		return fmt.Errorf("%w: grid_row runs %d > %d", ErrLimitExceeded, entryCount, ^uint16(0))
	}
	w.PatchUint16(countOffset, uint16(entryCount))
	return nil
}

func classifyCellContent(c CellContent) (CellContentKind, error) {
	//exhaustive:enforce
	switch c.Kind {
	case CellContentEmpty:
		return CellContentEmpty, nil
	case CellContentASCII:
		if c.Char < 0 || c.Char >= 0x80 {
			return 0, fmt.Errorf("%w: non-ASCII char 0x%x for CellContentASCII", ErrInvalidValue, c.Char)
		}
		return CellContentASCII, nil
	case CellContentRune:
		if !utf8.ValidRune(c.Char) {
			return 0, fmt.Errorf("%w: invalid Unicode scalar 0x%x", ErrInvalidValue, c.Char)
		}
		if c.Char < 0x80 {
			return CellContentASCII, nil
		}
		return CellContentRune, nil
	case CellContentGrapheme:
		if !utf8.ValidString(c.Grapheme) {
			return 0, fmt.Errorf("%w: cell.grapheme", ErrInvalidUTF8)
		}
		if len(c.Grapheme) == 0 || len(c.Grapheme) > MaxGraphemeBytes {
			return 0, fmt.Errorf("%w: cell.grapheme length %d outside 1..=%d", ErrLimitExceeded, len(c.Grapheme), MaxGraphemeBytes)
		}
		return CellContentGrapheme, nil
	}
	return 0, fmt.Errorf("%w: unknown cell content kind %d", ErrInvalidValue, c.Kind)
}

func decodeGridRow(expectedCols uint16, r *WireReader) (GridRow, error) {
	rawFlags, err := r.ReadUint8()
	if err != nil {
		return GridRow{}, err
	}
	flags := RowFlags(rawFlags)
	if err := flags.Validate(); err != nil {
		return GridRow{}, err
	}
	entryCount, err := r.ReadUint16()
	if err != nil {
		return GridRow{}, err
	}
	target := int(expectedCols)
	cells := make([]Cell, 0, target)
	var prevStyle *CellStyle

	for idx := uint16(0); idx < entryCount; idx++ {
		hdr, err := r.ReadUint8()
		if err != nil {
			return GridRow{}, err
		}
		if (hdr & 0x80) != 0 {
			return GridRow{}, fmt.Errorf("%w: reserved bit 7 set in cell_header 0x%02x", ErrInvalidValue, hdr)
		}
		width := CellWidth(hdr & 0x03)
		contentKind := CellContentKind((hdr >> 2) & 0x03)
		reusePrev := (hdr & (1 << 4)) != 0
		defaultStyle := (hdr & (1 << 5)) != 0
		hasRepeat := (hdr & (1 << 6)) != 0

		if reusePrev && defaultStyle {
			return GridRow{}, fmt.Errorf("%w: reuse_prev_style and default_style cannot both be set", ErrInvalidValue)
		}

		repeat := 1
		if hasRepeat {
			rep, err := r.ReadUint16()
			if err != nil {
				return GridRow{}, err
			}
			if rep == 0 {
				return GridRow{}, fmt.Errorf("%w: cell repeat count must be >= 1", ErrInvalidValue)
			}
			repeat = int(rep)
		}

		if len(cells)+repeat > target {
			return GridRow{}, fmt.Errorf("%w: decoded cells %d exceed row width %d", ErrInvalidValue, len(cells)+repeat, target)
		}

		var style CellStyle
		switch {
		case reusePrev:
			if prevStyle == nil {
				return GridRow{}, fmt.Errorf("%w: reuse_prev_style set on first run (idx %d)", ErrInvalidValue, idx)
			}
			style = *prevStyle
		case defaultStyle:
			style = CellStyle{}
		default:
			style, err = decodeCellStyle(r)
			if err != nil {
				return GridRow{}, err
			}
		}
		styleCopy := style
		prevStyle = &styleCopy

		var content CellContent
		//exhaustive:enforce
		switch contentKind {
		case CellContentEmpty:
			content = CellContent{Kind: CellContentEmpty}
		case CellContentASCII:
			b, err := r.ReadUint8()
			if err != nil {
				return GridRow{}, err
			}
			if b >= 0x80 {
				return GridRow{}, fmt.Errorf("%w: non-ASCII byte 0x%02x in cell.ascii", ErrInvalidValue, b)
			}
			content = CellContent{Kind: CellContentASCII, Char: rune(b)}
		case CellContentRune:
			scalar, err := r.ReadUint32()
			if err != nil {
				return GridRow{}, err
			}
			ch, err := decodeUnicodeScalar("cell.char", scalar)
			if err != nil {
				return GridRow{}, err
			}
			content = CellContent{Kind: CellContentRune, Char: ch}
		case CellContentGrapheme:
			n, err := r.ReadUint8()
			if err != nil {
				return GridRow{}, err
			}
			if n == 0 || int(n) > MaxGraphemeBytes {
				return GridRow{}, fmt.Errorf("%w: cell.grapheme length %d outside 1..=%d", ErrLimitExceeded, n, MaxGraphemeBytes)
			}
			raw, err := r.ReadExact(int(n))
			if err != nil {
				return GridRow{}, err
			}
			if !utf8.Valid(raw) {
				return GridRow{}, fmt.Errorf("%w: cell.grapheme", ErrInvalidUTF8)
			}
			content = CellContent{Kind: CellContentGrapheme, Grapheme: string(raw)}
		}

		cell := Cell{
			Content: content,
			Width:   width,
			Style:   style,
		}
		for rIdx := 0; rIdx < repeat; rIdx++ {
			cells = append(cells, cell)
		}
	}

	if len(cells) != target {
		return GridRow{}, fmt.Errorf("%w: decoded %d cells, expected %d", ErrInvalidValue, len(cells), target)
	}
	return GridRow{Flags: flags, Cells: cells}, nil
}

func decodeUnicodeScalar(field string, scalar uint32) (rune, error) {
	ch := rune(scalar)
	if scalar > utf8.MaxRune || !utf8.ValidRune(ch) {
		return 0, fmt.Errorf("%w: invalid Unicode scalar 0x%x for %s", ErrInvalidValue, scalar, field)
	}
	return ch, nil
}

// DirtyRow is a single modified row inside GRID_UPDATE.
type DirtyRow struct {
	RowIndex uint16
	Row      GridRow
}
